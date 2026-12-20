import { isStatusRole } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { graphAttributes, graphLenses, sceneOf, type GraphLens, type ReadNeighbourhood, type ReadNode, type Scene, type SceneOptions } from './index';

const options: SceneOptions = {
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: (type) => type,
  words: { relationship: (type) => type, stateLabel: (state) => state },
};

function resource(type: string, id: string, depth: number, namespace: string, attributes: Readonly<Record<string, unknown>> = {}): ReadNode {
  const scope = namespace === '' ? [] : [{ dimension: 'namespace', value: namespace }];
  const address = { provider: 'acme', authority: 'prod', type, scope, id };
  return {
    resource: {
      pluginID: 'acme',
      route: { connection: 'prod' },
      reference: { address },
      addressKey: JSON.stringify(['omniview.address.v1', address.provider, address.authority, type, scope.map(({ dimension, value }) => [dimension, value]), id]),
    },
    depth,
    state: 'live',
    unresolved: false,
    attributes,
  };
}

function read(nodes: readonly ReadNode[], links: ReadonlyArray<readonly [source: string, target: string, type: string]>): ReadNeighbourhood {
  const positions = new Map(nodes.map((node, index) => [node.resource.reference?.address.id, index]));
  const indexOf = (id: string): number => {
    const index = positions.get(id);
    if (index === undefined) {
      throw new Error(`Unknown fixture resource: ${id}`);
    }

    return index;
  };

  return {
    nodes,
    edges: links.map(([source, target, type]) => ({ source: indexOf(source), target: indexOf(target), type, from: '1000', to: '' })),
    coverage: { unobserved: [] },
    truncation: { truncated: false, causes: [] },
  };
}

const helmRelease = read(
  [
    resource('release', 'checkout-chart', 0, 'checkout', { team: 'storefront' }),
    resource('operator', 'release-controller', -1, ''),
    resource('ingress', 'shop-public', 1, 'checkout', { team: 'edge' }),
    resource('service', 'checkout-http', 1, 'checkout', { team: 'edge' }),
    resource('deployment', 'checkout-app', 1, 'checkout', { team: 'storefront' }),
    resource('replica set', 'checkout-r31', 2, 'checkout'),
    resource('pod', 'replica-a', 2, 'checkout', { zone: 'east', team: 'storefront' }),
    resource('pod', 'replica-b', 2, 'checkout', { zone: 'west', team: 'storefront' }),
    resource('host', 'worker-08', 3, '', { zone: 'east' }),
    resource('host', 'worker-03', 3, '', { zone: 'west' }),
  ],
  [
    ['release-controller', 'checkout-chart', 'manages'],
    ['checkout-chart', 'shop-public', 'manages'],
    ['checkout-chart', 'checkout-http', 'manages'],
    ['checkout-chart', 'checkout-app', 'manages'],
    ['checkout-app', 'checkout-r31', 'owns'],
    ['checkout-r31', 'replica-a', 'owns'],
    ['checkout-r31', 'replica-b', 'owns'],
    ['shop-public', 'checkout-http', 'exposes'],
    ['checkout-http', 'replica-a', 'selects'],
    ['checkout-http', 'replica-b', 'selects'],
    ['replica-a', 'worker-08', 'runs_on'],
    ['replica-b', 'worker-03', 'runs_on'],
  ],
);

const serviceDependencies = read(
  [
    resource('service', 'orders', 0, 'shop', { team: 'commerce' }),
    resource('gateway', 'api-gateway', -1, 'perimeter', { team: 'edge' }),
    resource('route', 'web-public', -2, 'perimeter', { team: 'edge' }),
    resource('operator', 'orders-controller', -1, 'shop'),
    resource('service', 'inventory', 1, 'shop', { zone: 'west', team: 'commerce' }),
    resource('store', 'orders-db', 1, 'data', { team: 'commerce' }),
    resource('stream', 'order-events', 2, 'data'),
    resource('host', 'compute-7', 2, '', { zone: 'west' }),
  ],
  [
    ['api-gateway', 'orders', 'exposes'],
    ['web-public', 'api-gateway', 'exposes'],
    ['orders-controller', 'orders', 'manages'],
    ['orders', 'inventory', 'uses'],
    ['inventory', 'orders', 'uses'],
    ['orders', 'orders-db', 'backed_by'],
    ['inventory', 'order-events', 'uses'],
    ['inventory', 'compute-7', 'runs_on'],
  ],
);

const examples = [
  {
    name: 'a Helm release',
    read: helmRelease,
    centre: 'checkout-chart',
    signedSteps: { 'checkout-chart': 0, 'release-controller': -1, 'shop-public': 1, 'checkout-http': 1, 'checkout-app': 1, 'checkout-r31': 2, 'replica-a': 2, 'replica-b': 2, 'worker-08': 3, 'worker-03': 3 },
    tiers: { 'release-controller': 0, 'checkout-chart': 1, 'shop-public': 2, 'checkout-http': 2, 'checkout-app': 2, 'checkout-r31': 3, 'replica-a': 3, 'replica-b': 3, 'worker-08': 4, 'worker-03': 4 },
    lanes: [{ tier: 0, label: 'operator' }, { tier: 1, label: 'release' }, { tier: 2, label: 'deployment, ingress, service' }, { tier: 3, label: 'pod, replica set' }, { tier: 4, label: 'host' }],
    scope: {
      frames: { checkout: 'scope' },
      members: { 'checkout-chart': 'checkout', 'shop-public': 'checkout', 'checkout-http': 'checkout', 'checkout-app': 'checkout', 'checkout-r31': 'checkout', 'replica-a': 'checkout', 'replica-b': 'checkout' },
    },
    placement: {
      frames: { east: 'custom', west: 'custom', 'east / worker-08': 'placement', 'west / worker-03': 'placement' },
      members: { 'worker-08': 'east', 'worker-03': 'west', 'replica-a': 'east / worker-08', 'replica-b': 'west / worker-03' },
    },
    boundaries: {
      'team=edge': ['checkout-http', 'shop-public'],
      'team=storefront': ['checkout-app', 'checkout-chart', 'replica-a', 'replica-b'],
      'zone=east': ['replica-a', 'worker-08'],
      'zone=west': ['replica-b', 'worker-03'],
    },
  },
  {
    name: 'a service dependency cycle',
    read: serviceDependencies,
    centre: 'orders',
    signedSteps: { orders: 0, 'api-gateway': -1, 'web-public': -2, 'orders-controller': -1, inventory: 1, 'orders-db': 1, 'order-events': 2, 'compute-7': 2 },
    tiers: { 'web-public': 0, 'api-gateway': 1, 'orders-controller': 1, orders: 2, inventory: 3, 'orders-db': 3, 'order-events': 4, 'compute-7': 4 },
    lanes: [{ tier: 0, label: 'route' }, { tier: 1, label: 'gateway, operator' }, { tier: 2, label: 'service' }, { tier: 3, label: 'service, store' }, { tier: 4, label: 'host, stream' }],
    scope: {
      frames: { perimeter: 'scope', shop: 'scope', data: 'scope' },
      members: { 'api-gateway': 'perimeter', 'web-public': 'perimeter', orders: 'shop', inventory: 'shop', 'orders-controller': 'shop', 'orders-db': 'data', 'order-events': 'data' },
    },
    placement: {
      frames: { west: 'custom', 'west / compute-7': 'placement' },
      members: { inventory: 'west / compute-7', 'compute-7': 'west' },
    },
    boundaries: {
      'team=commerce': ['inventory', 'orders', 'orders-db'],
      'team=edge': ['api-gateway', 'web-public'],
      'zone=west': ['compute-7', 'inventory'],
    },
  },
] as const;

const flowRelationships = ['exposes', 'selects', 'backed_by'] as const;
const lenses = [
  { name: 'ownership', spine: ['hierarchy'], spineRelationships: ['manages', 'owns'], direction: 'right', grouping: 'scope', relationships: 'all' },
  { name: 'traffic', spine: ['flow'], spineRelationships: flowRelationships, direction: 'right', grouping: 'scope', relationships: flowRelationships },
  { name: 'placement', spine: [], spineRelationships: [], direction: 'right', grouping: 'placement', relationships: ['runs_on', 'member_of'] },
  { name: 'dependencies', spine: ['flow', 'reference'], spineRelationships: [...flowRelationships, 'uses'], direction: 'down', grouping: 'none', relationships: 'all' },
] as const;

function edgeIds(fixture: ReadNeighbourhood, relationships: readonly string[] | 'all'): string[] {
  return fixture.edges
    .filter((edge) => relationships === 'all' || relationships.includes(edge.type))
    .map((edge) => JSON.stringify([edge.type, fixture.nodes[edge.source]?.resource.addressKey, fixture.nodes[edge.target]?.resource.addressKey, edge.from]))
    .sort();
}

function frameLabels(scene: Scene): Map<string, string> {
  const labels = new Map(scene.groups.map((group) => [group.id, group.label]));
  return new Map(scene.groups.map((group) => [group.id, group.parentId === undefined ? group.label : `${labels.get(group.parentId)} / ${group.label}`]));
}

function boundaryMembers(scene: Scene): Record<string, readonly string[]> {
  const labels = new Map(scene.nodes.map((node) => [node.id, node.label]));
  return Object.fromEntries(scene.boundaries.map(({ label, memberIds }) => [label, memberIds.map((id) => labels.get(id) ?? id).sort()]));
}

for (const example of examples) {
  describe(example.name, () => {
    it.each(lenses)('projects the $name lens with the right spine, filter, tiers and frames', ({ name, spine, spineRelationships, direction, grouping, relationships }) => {
      const scene = sceneOf(example.read, { ...options, lens: graphLenses[name] });
      expect(scene.direction).toBe(direction);
      expect(scene.spine).toEqual(spine);
      expect(scene.byId.get(scene.centreId)?.resource.reference.address.id).toBe(example.centre);
      expect(scene.nodes.map((node) => node.id)).toEqual(example.read.nodes.map((node) => node.resource.addressKey).sort());
      expect(scene.edges.map((edge) => edge.id)).toEqual(edgeIds(example.read, relationships));
      expect(scene.edges.filter((edge) => edge.role !== undefined && scene.spine.includes(edge.role)).map((edge) => edge.id)).toEqual(edgeIds(example.read, spineRelationships));
      expect([...scene.edgeById.keys()].sort()).toEqual(edgeIds(example.read, 'all'));
      expect(Object.fromEntries(scene.nodes.map((node) => [node.label, node.step]))).toEqual(example.signedSteps);
      expect(Object.fromEntries(scene.nodes.flatMap((node) => node.tier === undefined ? [] : [[node.label, node.tier]]))).toEqual(name === 'traffic' ? example.tiers : {});
      expect(scene.lanes).toEqual(name === 'traffic' ? example.lanes : []);
      expect(scene.boundaries).toEqual([]);

      const labels = frameLabels(scene);
      const frames = Object.fromEntries(scene.groups.map((group) => [labels.get(group.id), group.kind]));
      const members = Object.fromEntries(scene.nodes.flatMap((node) => node.groupId === undefined ? [] : [[node.label, labels.get(node.groupId)]]));
      const expected = grouping === 'none' ? { frames: {}, members: {} } : example[grouping];
      expect(frames).toEqual(expected.frames);
      expect(members).toEqual(expected.members);
      if (grouping === 'placement') {
        expect(scene.groups.every((group) => group.arrange === 'packed')).toBe(true);
      }
    });

    it.each(lenses)('adds overlapping fact boundaries to $name without replacing its frames or changing their IDs', ({ name }) => {
      const lens = graphLenses[name];
      const base = sceneOf(example.read, { ...options, lens });
      const scene = sceneOf(example.read, {
        ...options,
        lens: { ...lens, boundaries: [{ by: 'fact', name: 'team' }, { by: 'fact', name: 'zone' }] },
      });
      expect(boundaryMembers(scene)).toEqual(example.boundaries);
      expect(scene.groups).toEqual(base.groups);
      expect(scene.nodes.map(({ id, groupId }) => [id, groupId])).toEqual(base.nodes.map(({ id, groupId }) => [id, groupId]));
    });
  });
}

it('keeps the ring positions and semantic arrows when no lens is selected', () => {
  const scene = sceneOf(serviceDependencies, options);
  expect(Object.fromEntries(scene.nodes.map((node) => [node.label, node.step]))).toEqual({ orders: 0, 'api-gateway': 1, 'web-public': 2, 'orders-controller': 1, inventory: 1, 'orders-db': 1, 'order-events': 2, 'compute-7': 2 });
  const host = scene.nodes.find(({ label }) => label === 'compute-7');
  const workload = scene.nodes.find(({ label }) => label === 'inventory');
  expect(scene.edges.find(({ label }) => label === 'runs_on')).toMatchObject({ from: workload?.id, to: host?.id });
});

it('keeps user filters independent of the lens and leaves pruned resources out of lane headers', () => {
  const scene = sceneOf(serviceDependencies, { ...options, lens: graphLenses.traffic, hiddenRelationships: new Set(['exposes']), hiddenKinds: new Set(['host']) });
  expect(scene.nodes.map(({ label }) => label).sort()).toEqual(['inventory', 'order-events', 'orders', 'orders-controller', 'orders-db']);
  expect(scene.edges.map(({ label }) => label)).toEqual(['backed_by']);
  expect(scene.lanes).toEqual([{ tier: 0, label: 'operator' }, { tier: 1, label: 'service' }, { tier: 2, label: 'service, store' }, { tier: 3, label: 'stream' }]);
  expect(scene.relationshipFacets.find(({ id }) => id === 'exposes')).toMatchObject({ count: 2, checked: false });
  expect(scene.read).toEqual({ resources: 8, relationships: 8 });
  expect(scene.shown).toEqual({ resources: 5, relationships: 1 });
});

it('does not expose unavailable identities or status facts through frames or boundaries', () => {
  const pod = resource('pod', 'web', 0, 'visible', { status: 'Ready', statusRole: 'success', zone: 'public' });
  const hiddenHost = resource('hidden host', 'withheld-name', 1, 'withheld-scope', { status: 'withheld-status', statusRole: 'warning', zone: 'withheld-zone' });
  const stub: ReadNode = { ...hiddenHost, stub: { plugin: 'acme', type: 'hidden host' } };
  const unresolved: ReadNode = {
    ...resource('unresolved host', 'unresolved-name', 1, 'unresolved-scope', { status: 'unresolved-status', statusRole: 'error', zone: 'unresolved-zone' }),
    unresolved: true,
  };
  const fixture = read([pod, stub, unresolved], [['web', 'withheld-name', 'runs_on'], ['web', 'unresolved-name', 'runs_on']]);
  const lens: GraphLens = {
    ...graphLenses.placement,
    boundaries: [{ by: 'scope', dimension: 'namespace' }, { by: 'fact', name: 'status' }, { by: 'fact', name: 'statusRole' }],
  };

  expect(graphAttributes(lens, false)).toEqual(['zone']);
  const recorded = sceneOf(fixture, { ...options, lens, recordedStatus: true, isStatusRole });
  expect(recorded.byId.get(pod.resource.addressKey)?.attributes).toBe(pod.attributes);
  expect(recorded.byId.get(unresolved.resource.addressKey)?.attributes).toBeUndefined();
  expect(recorded.byId.has(stub.resource.addressKey)).toBe(false);
  expect(recorded.nodes.some((node) => node.status)).toBe(false);
  expect(boundaryMembers(recorded)).toEqual({ visible: ['web'] });

  expect(graphAttributes(lens, true)).toEqual(['status', 'statusRole', 'zone']);
  const scene = sceneOf(fixture, { ...options, lens, liveStatus: true, isStatusRole });
  expect(scene.byId.has(stub.resource.addressKey)).toBe(false);
  expect(scene.nodes.map(({ label }) => label).sort()).toEqual(['unresolved-name', 'web']);
  expect(scene.edges.map(({ to }) => to)).toEqual([pod.resource.addressKey]);
  expect(scene.groups.map(({ label }) => label)).toEqual(['public']);
  expect(scene.nodes.find(({ label }) => label === 'unresolved-name')?.groupId).toBeUndefined();
  expect(boundaryMembers(scene)).toEqual({ visible: ['web'], 'status=Ready': ['web'], 'statusRole=success': ['web'] });
  expect(scene.nodes.find(({ id }) => id === pod.resource.addressKey)?.status).toStrictEqual({ label: pod.attributes?.['status'] });
});
