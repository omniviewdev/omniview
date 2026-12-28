import { isStatusRole } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import {
  graphAttributes,
  graphLenses,
  offeredGraphLenses,
  projectGraph,
  sceneOf,
  type GraphLens,
  type ReadNeighbourhood,
  type ReadNode,
  type Scene,
  type SceneOptions,
} from './index';

const options: SceneOptions = {
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: (type) => type,
  words: { relationship: (type) => type, stateLabel: (state) => state },
};

function resource(
  type: string,
  id: string,
  depth: number,
  namespace: string,
  attributes: Readonly<Record<string, unknown>> = {},
): ReadNode {
  const scope = namespace === '' ? [] : [{ dimension: 'namespace', value: namespace }];
  const address = { provider: 'acme', authority: 'prod', type, scope, id };
  return {
    resource: {
      pluginID: 'acme',
      route: { connection: 'prod' },
      reference: { address },
      addressKey: JSON.stringify([
        'omniview.address.v1',
        address.provider,
        address.authority,
        type,
        scope.map(({ dimension, value }) => [dimension, value]),
        id,
      ]),
    },
    depth,
    state: 'live',
    unresolved: false,
    attributes,
  };
}

function read(
  nodes: readonly ReadNode[],
  links: ReadonlyArray<readonly [source: string, target: string, type: string]>,
): ReadNeighbourhood {
  const positions = new Map(
    nodes.map((node, index) => [node.resource.reference?.address.id, index]),
  );
  const indexOf = (id: string): number => {
    const index = positions.get(id);
    if (index === undefined) {
      throw new Error(`Unknown fixture resource: ${id}`);
    }

    return index;
  };

  return {
    nodes,
    edges: links.map(([source, target, type]) => ({
      source: indexOf(source),
      target: indexOf(target),
      type,
      from: '1000',
      to: '',
    })),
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
    signedSteps: {
      'checkout-chart': 0,
      'release-controller': -1,
      'shop-public': 1,
      'checkout-http': 1,
      'checkout-app': 1,
      'checkout-r31': 2,
      'replica-a': 2,
      'replica-b': 2,
      'worker-08': 3,
      'worker-03': 3,
    },
    tiers: {
      'release-controller': 0,
      'checkout-chart': 1,
      'shop-public': 2,
      'checkout-http': 2,
      'checkout-app': 2,
      'checkout-r31': 3,
      'replica-a': 3,
      'replica-b': 3,
      'worker-08': 4,
      'worker-03': 4,
    },
    lanes: [
      { tier: 0, label: 'operator' },
      { tier: 1, label: 'release' },
      { tier: 2, label: 'deployment, ingress, service' },
      { tier: 3, label: 'pod, replica set' },
      { tier: 4, label: 'host' },
    ],
    networks: { checkout: 'network' },
    selections: { 'checkout-http': ['replica-a', 'replica-b'] },
    scope: {
      frames: { checkout: 'scope' },
      members: {
        'checkout-chart': 'checkout',
        'shop-public': 'checkout',
        'checkout-http': 'checkout',
        'checkout-app': 'checkout',
        'checkout-r31': 'checkout',
        'replica-a': 'checkout',
        'replica-b': 'checkout',
      },
    },
    placement: {
      frames: {
        east: 'custom',
        west: 'custom',
        'east / worker-08': 'placement',
        'west / worker-03': 'placement',
      },
      members: {
        'worker-08': 'east',
        'worker-03': 'west',
        'replica-a': 'east / worker-08',
        'replica-b': 'west / worker-03',
      },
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
    signedSteps: {
      orders: 0,
      'api-gateway': -1,
      'web-public': -2,
      'orders-controller': -1,
      inventory: 1,
      'orders-db': 1,
      'order-events': 2,
      'compute-7': 2,
    },
    tiers: {
      'web-public': 0,
      'api-gateway': 1,
      'orders-controller': 1,
      orders: 2,
      inventory: 3,
      'orders-db': 3,
      'order-events': 4,
      'compute-7': 4,
    },
    lanes: [
      { tier: 0, label: 'route' },
      { tier: 1, label: 'gateway, operator' },
      { tier: 2, label: 'service' },
      { tier: 3, label: 'service, store' },
      { tier: 4, label: 'host, stream' },
    ],
    networks: { perimeter: 'network', shop: 'network', data: 'network' },
    selections: {},
    scope: {
      frames: { perimeter: 'scope', shop: 'scope', data: 'scope' },
      members: {
        'api-gateway': 'perimeter',
        'web-public': 'perimeter',
        orders: 'shop',
        inventory: 'shop',
        'orders-controller': 'shop',
        'orders-db': 'data',
        'order-events': 'data',
      },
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
  {
    name: 'ownership',
    spine: ['hierarchy'],
    spineRelationships: ['manages', 'owns'],
    direction: 'right',
    grouping: 'scope',
    relationships: 'all',
  },
  {
    name: 'traffic',
    spine: ['flow'],
    spineRelationships: flowRelationships,
    direction: 'right',
    grouping: 'scope',
    relationships: flowRelationships,
  },
  {
    name: 'placement',
    spine: [],
    spineRelationships: [],
    direction: 'right',
    grouping: 'placement',
    relationships: ['runs_on', 'member_of'],
  },
  {
    name: 'dependencies',
    spine: ['flow', 'reference'],
    spineRelationships: [...flowRelationships, 'uses'],
    direction: 'down',
    grouping: 'none',
    relationships: 'all',
  },
] as const;

function edgeIds(fixture: ReadNeighbourhood, relationships: readonly string[] | 'all'): string[] {
  return fixture.edges
    .filter((edge) => relationships === 'all' || relationships.includes(edge.type))
    .map((edge) =>
      JSON.stringify([
        edge.type,
        fixture.nodes[edge.source]?.resource.addressKey,
        fixture.nodes[edge.target]?.resource.addressKey,
        edge.from,
      ]),
    )
    .sort();
}

function frameLabels(scene: Scene): Map<string, string> {
  const labels = new Map(scene.groups.map((group) => [group.id, group.label]));
  return new Map(
    scene.groups.map((group) => [
      group.id,
      group.parentId === undefined ? group.label : `${labels.get(group.parentId)} / ${group.label}`,
    ]),
  );
}

function boundaryMembers(scene: Scene): Record<string, readonly string[]> {
  const labels = new Map(scene.nodes.map((node) => [node.id, node.label]));
  return Object.fromEntries(
    scene.boundaries.map(({ label, memberIds }) => [
      label,
      memberIds.map((id) => labels.get(id) ?? id).sort(),
    ]),
  );
}

for (const example of examples) {
  describe(example.name, () => {
    it.each(lenses)(
      'projects the $name lens with the right spine, filter, tiers and frames',
      ({ name, spine, spineRelationships, direction, grouping, relationships }) => {
        const scene = sceneOf(example.read, { ...options, lens: graphLenses[name] });
        expect(scene.direction).toBe(direction);
        expect(scene.spine).toEqual(spine);
        expect(scene.byId.get(scene.centreId)?.resource.reference.address.id).toBe(example.centre);
        expect(scene.nodes.map((node) => node.id)).toEqual(
          example.read.nodes.map((node) => node.resource.addressKey).sort(),
        );
        expect(scene.edges.map((edge) => edge.id)).toEqual(edgeIds(example.read, relationships));
        expect(
          scene.edges
            .filter((edge) => edge.role !== undefined && scene.spine.includes(edge.role))
            .map((edge) => edge.id),
        ).toEqual(edgeIds(example.read, spineRelationships));
        expect([...scene.edgeById.keys()].sort()).toEqual(edgeIds(example.read, 'all'));
        expect(Object.fromEntries(scene.nodes.map((node) => [node.label, node.step]))).toEqual(
          example.signedSteps,
        );
        expect(
          Object.fromEntries(
            scene.nodes.flatMap((node) =>
              node.tier === undefined ? [] : [[node.label, node.tier]],
            ),
          ),
        ).toEqual(name === 'traffic' ? example.tiers : {});
        expect(scene.lanes).toEqual(name === 'traffic' ? example.lanes : []);
        expect(boundaryMembers(scene)).toEqual(name === 'traffic' ? example.selections : {});

        const labels = frameLabels(scene);
        const frames = Object.fromEntries(
          scene.groups.map((group) => [labels.get(group.id), group.kind]),
        );
        const members = Object.fromEntries(
          scene.nodes.flatMap((node) =>
            node.groupId === undefined ? [] : [[node.label, labels.get(node.groupId)]],
          ),
        );
        const expected = grouping === 'none' ? { frames: {}, members: {} } : example[grouping];
        expect(frames).toEqual(name === 'traffic' ? example.networks : expected.frames);
        expect(members).toEqual(expected.members);
        if (grouping === 'placement') {
          expect(scene.groups.every((group) => group.arrange === 'packed')).toBe(true);
        }
      },
    );

    it.each(lenses)(
      'adds overlapping fact boundaries to $name without replacing its frames or changing their IDs',
      ({ name }) => {
        const lens = graphLenses[name];
        const base = sceneOf(example.read, { ...options, lens });
        const scene = sceneOf(example.read, {
          ...options,
          lens: {
            ...lens,
            boundaries: [
              { by: 'fact', name: 'team' },
              { by: 'fact', name: 'zone' },
            ],
          },
        });
        expect(boundaryMembers(scene)).toEqual(example.boundaries);
        expect(scene.groups).toEqual(base.groups);
        expect(scene.nodes.map(({ id, groupId }) => [id, groupId])).toEqual(
          base.nodes.map(({ id, groupId }) => [id, groupId]),
        );
      },
    );
  });
}

it('requests distinct grouping facts without a lens and no facts for a recorded selection', () => {
  expect(
    graphAttributes(
      {
        groupBy: [{ by: 'fact', name: 'zone' }],
        boundaries: [
          { by: 'fact', name: 'zone' },
          { by: 'fact', name: 'team' },
        ],
      },
      true,
    ),
  ).toEqual(['status', 'statusRole', 'zone', 'team']);
  expect(graphAttributes(graphLenses.traffic, false)).toEqual([]);
});

it('carries real network crossings and signed tiers without creating a frame for an unscoped end', () => {
  const scene = sceneOf(serviceDependencies, { ...options, lens: graphLenses.traffic });
  const frames = new Map(scene.nodes.map(({ id, groupId }) => [id, groupId]));
  const labels = frameLabels(scene);
  const paths = scene.edges.map(({ from, to }) => [
    labels.get(frames.get(from) ?? ''),
    labels.get(frames.get(to) ?? ''),
  ]);
  expect(paths).toEqual([
    ['shop', 'data'],
    ['perimeter', 'shop'],
    ['perimeter', 'perimeter'],
  ]);
  expect(scene.nodes.find(({ label }) => label === 'compute-7')?.groupId).toBeUndefined();
  expect(
    scene.nodes.filter(({ step }) => step < 0).every(({ tier }) => tier !== undefined && tier < 2),
  ).toBe(true);
  expect(
    scene.nodes.filter(({ step }) => step > 0).every(({ tier }) => tier !== undefined && tier > 2),
  ).toBe(true);
});

it('uses declared flow roles before filtering the lens, without interpreting labels or treating all flow as selection', () => {
  const fixture = read(
    [resource('item', 'a', 0, ''), resource('item', 'b', -1, ''), resource('item', 'c', 1, '')],
    [
      ['a', 'b', 'acme.routes'],
      ['a', 'c', 'uses'],
    ],
  );
  const readWithLabels = {
    ...fixture,
    edges: fixture.edges.map((line) => ({ ...line, label: 'selects' })),
  };
  const graphVisuals = {
    get: () =>
      ({
        id: 1,
        graph: { relations: [{ type: 'acme.routes', role: 'flow', first: 'target' }] },
      }) as const,
  };
  const traffic = sceneOf(readWithLabels, { ...options, graphVisuals, lens: graphLenses.traffic });
  const placement = sceneOf(readWithLabels, {
    ...options,
    graphVisuals,
    lens: graphLenses.placement,
  });
  expect(traffic.centreRoles).toEqual(['flow', 'reference']);
  expect(placement.centreRoles).toEqual(traffic.centreRoles);
  expect(placement.edges).toEqual([]);
  expect(traffic.edges).toMatchObject([
    { from: fixture.nodes[1]?.resource.addressKey, to: traffic.centreId, role: 'flow' },
  ]);
  expect(traffic.boundaries).toEqual([]);
  expect(traffic.groups).toEqual([]);
  expect(
    sceneOf(readWithLabels, {
      ...options,
      graphVisuals,
      lens: graphLenses.traffic,
      hiddenRelationships: new Set(['acme.routes']),
    }).centreRoles,
  ).toEqual(['reference']);
});

it('does not promote an unavailable selector, its scope or an equivalence to a network or dependency choice', () => {
  const fixture = read(
    [
      resource('item', 'a', 0, ''),
      { ...resource('item', 'b', -1, 'unresolved'), unresolved: true },
      { ...resource('item', 'c', -1, 'hidden'), stub: { plugin: 'acme', type: 'item' } },
      resource('item', 'd', 1, ''),
    ],
    [
      ['b', 'a', 'selects'],
      ['c', 'a', 'selects'],
      ['a', 'd', 'same_resource'],
    ],
  );
  const scene = sceneOf(fixture, { ...options, lens: graphLenses.traffic });
  expect(scene.centreRoles).toEqual([]);
  expect(scene.boundaries).toEqual([]);
  expect(scene.groups).toEqual([]);
  expect(scene.nodes.find(({ label }) => label === 'b')?.sublabel).toBeUndefined();
  expect(scene.lanes).toEqual([
    { tier: 0, label: 'item' },
    { tier: 1, label: 'item' },
  ]);
});

it('offers a lens no choice for a stub that a page draws, and puts it in no frame, lane or boundary', () => {
  const fixture = read(
    [
      resource('item', 'a', 0, ''),
      { ...resource('item', 'c', -1, 'hidden'), stub: { plugin: 'acme', type: 'other' } },
      resource('item', 'd', 1, ''),
    ],
    [
      ['c', 'a', 'selects'],
      ['a', 'd', 'same_resource'],
    ],
  );
  const scene = sceneOf(fixture, {
    ...options,
    lens: graphLenses.traffic,
    words: { ...options.words, stub: 'Not readable' },
  });

  expect(scene.nodes.map(({ label }) => label).sort()).toEqual(['a', 'd', 'other']);
  expect(scene.centreRoles).toEqual([]);
  expect(scene.boundaries).toEqual([]);
  expect(scene.groups).toEqual([]);
});

it('keeps both directed references of a dependency cycle in the downward spine for the layout to mark', () => {
  const scene = sceneOf(serviceDependencies, { ...options, lens: graphLenses.dependencies });
  const labels = new Map(scene.nodes.map(({ id, label }) => [id, label]));
  const links = scene.edges.filter(({ role }) => role !== undefined && scene.spine.includes(role));
  expect(scene.direction).toBe('down');
  expect(
    links
      .filter(({ role }) => role === 'reference')
      .map(({ from, to }) => [labels.get(from), labels.get(to)]),
  ).toEqual([
    ['inventory', 'orders'],
    ['inventory', 'order-events'],
    ['orders', 'inventory'],
  ]);
  expect(links.every(({ directed }) => directed !== false)).toBe(true);
  expect(scene.nodes.find(({ label }) => label === 'api-gateway')?.step).toBe(-1);
  expect(scene.nodes.find(({ label }) => label === 'inventory')?.step).toBe(1);
});

it('projects a graph without a centre using the same lens and keeps disconnected resources without inventing connections', () => {
  const scene = sceneOf(helmRelease, { ...options, lens: graphLenses.traffic });
  const nodes = [...scene.byId.values()].reverse();
  const edges = [...scene.edgeById.values()].reverse();
  const original = nodes.map(({ id }) => id);
  const drawing = projectGraph(
    nodes,
    [
      ...edges,
      {
        id: 'missing',
        source: 'absent',
        target: scene.centreId,
        edge: { type: 'selects', to: '' },
      },
    ],
    { ...options, lens: graphLenses.traffic },
  );
  expect(drawing.nodes).toEqual(scene.nodes);
  expect(drawing.edges).toEqual(scene.edges);
  expect(drawing.groups).toEqual(scene.groups);
  expect(drawing.boundaries).toEqual(scene.boundaries);
  expect(drawing.lanes).toEqual(scene.lanes);
  expect(nodes.map(({ id }) => id)).toEqual(original);
  const disconnected = projectGraph(nodes, [], { ...options, lens: graphLenses.dependencies });
  expect(disconnected.nodes.map(({ id }) => id)).toEqual(scene.nodes.map(({ id }) => id));
  expect(disconnected.edges).toEqual([]);
});

it('keeps the ring positions and semantic arrows when no lens is selected', () => {
  const scene = sceneOf(serviceDependencies, options);
  expect(Object.fromEntries(scene.nodes.map((node) => [node.label, node.step]))).toEqual({
    orders: 0,
    'api-gateway': 1,
    'web-public': 2,
    'orders-controller': 1,
    inventory: 1,
    'orders-db': 1,
    'order-events': 2,
    'compute-7': 2,
  });
  const host = scene.nodes.find(({ label }) => label === 'compute-7');
  const workload = scene.nodes.find(({ label }) => label === 'inventory');
  expect(scene.edges.find(({ label }) => label === 'runs_on')).toMatchObject({
    from: workload?.id,
    to: host?.id,
  });
});

it('keeps user filters independent of the lens and leaves pruned resources out of lane headers', () => {
  const scene = sceneOf(serviceDependencies, {
    ...options,
    lens: graphLenses.traffic,
    hiddenRelationships: new Set(['exposes']),
    hiddenKinds: new Set(['host']),
  });
  expect(scene.nodes.map(({ label }) => label).sort()).toEqual([
    'inventory',
    'order-events',
    'orders',
    'orders-controller',
    'orders-db',
  ]);
  expect(scene.edges.map(({ label }) => label)).toEqual(['backed_by']);
  expect(scene.lanes).toEqual([
    { tier: 0, label: 'operator' },
    { tier: 1, label: 'service' },
    { tier: 2, label: 'service, store' },
    { tier: 3, label: 'stream' },
  ]);
  expect(scene.relationshipFacets.find(({ id }) => id === 'exposes')).toMatchObject({
    count: 2,
    checked: false,
  });
  expect(scene.read).toEqual({ resources: 8, relationships: 8 });
  expect(scene.shown).toEqual({ resources: 5, relationships: 1 });
});

describe('the lenses a centre offers', () => {
  const pack: GraphLens = { ...graphLenses.ownership, id: 'acme.team', label: 'Team' };
  const choices = [...Object.values(graphLenses), pack];
  const idsOf = (roles: Scene['centreRoles'], active?: GraphLens) =>
    offeredGraphLenses(choices, roles, active).map(({ id }) => id);
  const rolesOf = (fixture: ReadNeighbourhood, over: Partial<SceneOptions> = {}) =>
    sceneOf(fixture, { ...options, layout: 'flow', ...over }).centreRoles;

  it('offers Traffic and Dependencies only to a centre whose lines can draw them, in the Helm release and the service dependencies', () => {
    // The release is reached by ownership alone: its Ingress, Service and Pods are further than a step away.
    expect(rolesOf(helmRelease)).toEqual(['hierarchy']);
    expect(idsOf(rolesOf(helmRelease))).toEqual(['ownership', 'placement', 'acme.team']);
    // The service takes traffic from a gateway and depends on another service, which depends on it.
    expect(rolesOf(serviceDependencies)).toEqual(
      expect.arrayContaining(['flow', 'reference', 'hierarchy']),
    );
    expect(offeredGraphLenses(choices, rolesOf(serviceDependencies))).toBe(choices);
  });

  it('offers Dependencies for a reference alone, keeps the lens in use whatever a filter hides, and offers neither before a read', () => {
    expect(idsOf(['hierarchy', 'reference'])).toEqual([
      'ownership',
      'placement',
      'dependencies',
      'acme.team',
    ]);
    expect(idsOf(['placement'], graphLenses.traffic)).toEqual([
      'ownership',
      'traffic',
      'placement',
      'acme.team',
    ]);
    expect(idsOf(['placement'], graphLenses.dependencies)).toEqual([
      'ownership',
      'placement',
      'dependencies',
      'acme.team',
    ]);
    expect(idsOf(undefined)).toEqual(['ownership', 'placement', 'acme.team']);
    // A relationship the person hid is not a line to the centre, but the lens in use stays.
    const hidden = { hiddenRelationships: new Set(['uses', 'exposes', 'backed_by']) };
    expect(rolesOf(serviceDependencies, hidden)).toEqual(['hierarchy']);
    expect(idsOf(rolesOf(serviceDependencies, hidden))).toEqual([
      'ownership',
      'placement',
      'acme.team',
    ]);
    expect(idsOf(rolesOf(serviceDependencies, hidden), graphLenses.dependencies)).toEqual([
      'ownership',
      'placement',
      'dependencies',
      'acme.team',
    ]);
  });

  it('knows a preset by its id, so a copy of one, as a lens that crossed a boundary or was derived from it is, is offered and kept the same way', () => {
    const traffic = { ...graphLenses.traffic, direction: 'down' } satisfies GraphLens;
    const dependencies = structuredClone(graphLenses.dependencies);
    const copies = [graphLenses.ownership, traffic, dependencies, pack];
    const offered = (roles: Scene['centreRoles'], active?: GraphLens) =>
      offeredGraphLenses(copies, roles, active);
    expect(offered(['hierarchy'])).toEqual([graphLenses.ownership, pack]);
    expect(offered(['hierarchy'], { ...graphLenses.traffic })).toEqual([
      graphLenses.ownership,
      traffic,
      pack,
    ]);
    expect(offered(['hierarchy'], structuredClone(graphLenses.dependencies))).toEqual([
      graphLenses.ownership,
      dependencies,
      pack,
    ]);
    expect(offered(['hierarchy', 'reference'])).toEqual([
      graphLenses.ownership,
      dependencies,
      pack,
    ]);
    expect(offered(['flow'])).toBe(copies);
  });
});

it('does not expose unavailable identities or status facts through frames or boundaries', () => {
  const pod = resource('pod', 'web', 0, 'visible', {
    status: 'Ready',
    statusRole: 'success',
    zone: 'public',
  });
  const hiddenHost = resource('hidden host', 'withheld-name', 1, 'withheld-scope', {
    status: 'withheld-status',
    statusRole: 'warning',
    zone: 'withheld-zone',
  });
  const stub: ReadNode = { ...hiddenHost, stub: { plugin: 'acme', type: 'hidden host' } };
  const unresolved: ReadNode = {
    ...resource('unresolved host', 'unresolved-name', 1, 'unresolved-scope', {
      status: 'unresolved-status',
      statusRole: 'error',
      zone: 'unresolved-zone',
    }),
    unresolved: true,
  };
  const fixture = read(
    [pod, stub, unresolved],
    [
      ['web', 'withheld-name', 'runs_on'],
      ['web', 'unresolved-name', 'runs_on'],
    ],
  );
  const lens: GraphLens = {
    ...graphLenses.placement,
    boundaries: [
      { by: 'scope', dimension: 'namespace' },
      { by: 'fact', name: 'status' },
      { by: 'fact', name: 'statusRole' },
    ],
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
  expect(boundaryMembers(scene)).toEqual({
    visible: ['web'],
    'status=Ready': ['web'],
    'statusRole=success': ['web'],
  });
  expect(scene.nodes.find(({ id }) => id === pod.resource.addressKey)?.status).toStrictEqual({
    label: pod.attributes?.['status'],
  });
});
