import type { CanvasEdge, GraphGroup, GraphKind, CanvasNode, GraphNouns } from '@omniviewdev/kit';

// The graphs of the examples and of the tests: neutral (an application, its releases and instances, its settings and credential, the host an instance runs on) and made without a random number, so that a graph is the same on every
// visit and in every run. Development only: this module is in the examples entry's graph and never in the root entry.

export const SAMPLE_KINDS: Readonly<Record<string, GraphKind>> = {
  application: { label: 'Application', hue: 'purple', glyph: 'layers' },
  release: { label: 'Release', hue: 'blue', glyph: 'boxes' },
  instance: { label: 'Instance', hue: 'cyan', glyph: 'box' },
  settings: { label: 'Settings', hue: 'gray', glyph: 'file-cog' },
  credential: { label: 'Credential', hue: 'gray', glyph: 'key-round' },
  host: { label: 'Host', hue: 'amber', glyph: 'server' },
  route: { label: 'Route', hue: 'green', glyph: 'split' },
};

/** What the things of the sample graphs are called, in the caller's words: the list says "12 resources and 11 connections", and a screen reader "3 more connections". */
export const SAMPLE_NOUNS: GraphNouns = { node: { noun: 'resource', plural: 'resources' }, edge: { noun: 'connection', plural: 'connections' } };

export type SampleGraph = { readonly nodes: readonly CanvasNode[]; readonly edges: readonly CanvasEdge[] };

const edge = (id: string, from: string, to: string, label: string | undefined, rest: Partial<CanvasEdge> = {}): CanvasEdge => ({ id, from, to, label, state: 'present', ...rest });

/** The smallest graph: the application, the settings it uses and the release it owns. */
export function basicGraph(): SampleGraph {
  return {
    nodes: [
      { id: 'app', kind: 'application', label: 'checkout-api', sublabel: undefined, step: 0, state: 'present', live: true },
      { id: 'cfg', kind: 'settings', label: 'checkout-api-config', step: 1, state: 'present', live: true },
      { id: 'rel', kind: 'release', label: '…-7f5b9c6d4', step: 1, state: 'present', live: true },
    ],
    edges: [edge('e1', 'app', 'cfg', 'uses'), edge('e2', 'app', 'rel', 'owns')],
  };
}

/**
 * Every state of a node and of a connection in one picture: the application in the middle; a release that is selected by the caller and holds three instances; an instance with two
 * connections left out; an instance that was removed; settings that were last seen before a gap; instances that could not be observed; a route that is connected but not shown yet.
 */
export function statesGraph(): SampleGraph {
  return {
    nodes: [
      { id: 'app', kind: 'application', label: 'checkout-api', sublabel: 'Application', step: 0, state: 'present', live: true },
      { id: 'rel', kind: 'release', label: '…-7f5b9c6d4', sublabel: '3 instances', step: 1, state: 'present', live: true },
      { id: 'cfg', kind: 'settings', label: 'checkout-api-config', sublabel: 'Last seen Dec 2, 18:12', step: 1, state: 'last-seen', stateLabel: 'Last seen Dec 2, 18:12' },
      { id: 'miss', kind: 'instance', label: 'Instances', sublabel: 'not observed', step: 1, state: 'unknown', stateLabel: 'Not observed' },
      { id: 'inst', kind: 'instance', label: '…-bz8lp', sublabel: 'Running', step: 2, state: 'present', hiddenConnections: 2, live: true },
      { id: 'gone', kind: 'instance', label: '…-2xk4q', sublabel: 'Removed Dec 4', step: 2, state: 'removed', stateLabel: 'Removed Dec 4, 14:24:33' },
      { id: 'route', kind: 'route', label: 'checkout-api', sublabel: 'Not shown yet', step: 1, state: 'unavailable', stateLabel: 'Not shown yet' },
    ],
    edges: [
      edge('e1', 'app', 'rel', 'owns'),
      edge('e2', 'rel', 'inst', 'owns'),
      edge('e3', 'rel', 'gone', 'owned', { state: 'removed' }),
      edge('e4', 'app', 'cfg', 'uses', { state: 'last-seen' }),
      edge('e5', 'app', 'miss', 'owns', { state: 'last-seen' }),
      edge('e6', 'route', 'app', undefined, { state: 'unavailable' }),
    ],
  };
}

/** The neighbourhood of the screens: an application with its releases, the instances of the live one, settings and a credential, 2 steps. */
export function neighbourhoodGraph(): SampleGraph {
  return {
    nodes: [
      { id: 'app', kind: 'application', label: 'checkout-api', sublabel: 'Application', step: 0, state: 'present', live: true },
      { id: 'rel-b', kind: 'release', label: '…-7f5b9c6d4', sublabel: '3 instances', step: 1, state: 'present', live: true },
      { id: 'rel-a', kind: 'release', label: '…-6c9d4f7b8', sublabel: '0 instances', step: 1, state: 'present', live: true },
      { id: 'rel-c', kind: 'release', label: '…-5b8c7d9f6', sublabel: '0 instances', step: 1, state: 'present', live: true },
      { id: 'cfg', kind: 'settings', label: 'checkout-api-config', step: 1, state: 'present', hiddenConnections: 9, live: true },
      { id: 'db', kind: 'credential', label: 'checkout-api-db', step: 1, state: 'present', hiddenConnections: 9, live: true },
      { id: 'i1', kind: 'instance', label: '…-bz8lp', sublabel: 'Running', step: 2, state: 'present', hiddenConnections: 2, live: true },
      { id: 'i2', kind: 'instance', label: '…-m4v2r', sublabel: 'Running', step: 2, state: 'present', hiddenConnections: 2, live: true },
      { id: 'i3', kind: 'instance', label: '…-t6k9x', sublabel: 'Running', step: 2, state: 'present', hiddenConnections: 2, live: true },
      { id: 'g1', kind: 'instance', label: '…-hq5dn', sublabel: 'Removed Dec 4', step: 2, state: 'removed', stateLabel: 'Removed Dec 4, 14:25' },
      { id: 'g2', kind: 'instance', label: '…-9wm7t', sublabel: 'Removed Dec 4', step: 2, state: 'removed', stateLabel: 'Removed Dec 4, 14:22' },
      { id: 'g3', kind: 'instance', label: '…-2xk4q', sublabel: 'Removed Dec 4', step: 2, state: 'removed', stateLabel: 'Removed Dec 4, 14:24' },
    ],
    edges: [
      edge('a1', 'app', 'rel-b', 'owns'),
      edge('a2', 'app', 'rel-a', 'owns'),
      edge('a3', 'app', 'rel-c', 'owns'),
      edge('a4', 'app', 'cfg', 'uses'),
      edge('a5', 'app', 'db', 'uses'),
      edge('b1', 'rel-b', 'i1', 'owns'),
      edge('b2', 'rel-b', 'i2', 'owns'),
      edge('b3', 'rel-b', 'i3', 'owns'),
      edge('c1', 'rel-a', 'g1', 'owns', { state: 'removed' }),
      edge('c2', 'rel-a', 'g2', 'owns', { state: 'removed' }),
      edge('c3', 'rel-a', 'g3', 'owns', { state: 'removed' }),
    ],
  };
}

/**
 * An application three steps out, as a real one is: its two releases, the three instances of the live one, and what the instances use and run on (the settings, the credential, the account they run as, the host). Ten resources and
 * seventeen connections, names as long as real names are: more than a ring layout draws at a readable size in a box of a page's width, which is what the fit's smallest scale is for.
 */
export function reachGraph(): SampleGraph {
  const instances = ['checkout-api-59c6776b8b-crhsq', 'checkout-api-59c6776b8b-spkpr', 'checkout-api-59c6776b8b-tb7kf'];
  return {
    nodes: [
      { id: 'app', kind: 'application', label: 'checkout-api', sublabel: 'Application', step: 0, state: 'present', live: true },
      { id: 'rel-b', kind: 'release', label: 'checkout-api-59c6776b8b', sublabel: '3 instances', step: 1, state: 'present', live: true },
      { id: 'rel-a', kind: 'release', label: 'checkout-api-bf88945f4', sublabel: '0 instances', step: 1, state: 'present', live: true },
      ...instances.map((label, index): CanvasNode => ({ id: `i${String(index)}`, kind: 'instance', label, sublabel: 'Running', step: 2, state: 'present', live: true })),
      { id: 'cfg', kind: 'settings', label: 'checkout-config', step: 3, state: 'present', live: true },
      { id: 'db', kind: 'credential', label: 'checkout-db', step: 3, state: 'present', live: true },
      { id: 'acct', kind: 'credential', label: 'default', step: 3, state: 'present', live: true },
      { id: 'host', kind: 'host', label: 'node-1', step: 3, state: 'present', live: true },
    ],
    edges: [
      edge('a1', 'app', 'rel-b', 'owns'),
      edge('a2', 'app', 'rel-a', 'owns'),
      ...instances.flatMap((_, index) => {
        const id = `i${String(index)}`;
        return [
          edge(`o${String(index)}`, 'rel-b', id, 'owns'),
          edge(`c${String(index)}`, id, 'cfg', 'uses'),
          edge(`d${String(index)}`, id, 'db', 'uses'),
          edge(`s${String(index)}`, id, 'acct', 'uses'),
          edge(`h${String(index)}`, id, 'host', 'runs on'),
        ];
      }),
    ],
  };
}

/** The same neighbourhood compared with another time: what was added, removed and changed, on nodes and connections. */
export function compareGraph(): SampleGraph {
  const base = neighbourhoodGraph();
  const marks: Readonly<Record<string, Partial<CanvasNode>>> = {
    app: { mark: 'changed' },
    'rel-b': { mark: 'added' },
    'rel-a': { mark: 'changed' },
    i1: { mark: 'added' },
    i2: { mark: 'added' },
    i3: { mark: 'added' },
    db: { mark: 'added' },
    g1: { mark: 'removed' },
    g2: { mark: 'removed' },
    g3: { mark: 'removed' },
  };
  const edgeMarks: Readonly<Record<string, CanvasEdge['mark']>> = { a1: 'added', a5: 'added', b1: 'added', b2: 'added', b3: 'added', c1: 'removed', c2: 'removed', c3: 'removed' };
  return {
    nodes: base.nodes.map((node) => ({ ...node, ...marks[node.id] })),
    edges: base.edges.map((item) => (edgeMarks[item.id] === undefined ? item : { ...item, mark: edgeMarks[item.id] })),
  };
}

/**
 * A chain of ownership with the things it uses at the sides, for the layered layout: an application above a release above an instance, the instance in the middle. The settings and the credential it uses, the host it runs
 * on and that host's other instances are on the outer ring, and a route that selects it is not shown yet.
 */
export function chainGraph(): SampleGraph {
  return {
    nodes: [
      { id: 'inst', kind: 'instance', label: 'checkout-api-7f5b9c6d4-bz8lp', sublabel: 'Instance · Running', step: 0, state: 'present', live: true },
      { id: 'rel', kind: 'release', label: '…-7f5b9c6d4', sublabel: '3 instances', step: 1, state: 'present', live: true },
      { id: 'app', kind: 'application', label: 'checkout-api', sublabel: 'Application', step: 1, state: 'present', live: true },
      { id: 'sib', kind: 'instance', label: '2 other instances', sublabel: 'of this release', step: 2, state: 'group', hiddenConnections: 2 },
      { id: 'cfg', kind: 'settings', label: 'checkout-api-config', sublabel: 'used by 11 others', step: 2, state: 'present', hiddenConnections: 11, live: true },
      { id: 'db', kind: 'credential', label: 'checkout-api-db', sublabel: 'used by 11 others', step: 2, state: 'present', hiddenConnections: 11, live: true },
      { id: 'host', kind: 'host', label: 'ip-10-0-3-17', sublabel: 'Host', step: 2, state: 'present', live: true },
      { id: 'o1', kind: 'instance', label: '…-r8x2m', sublabel: 'ingest-api', step: 3, state: 'present', live: true },
      { id: 'o2', kind: 'instance', label: '…-t4n6c', sublabel: 'payments-worker', step: 3, state: 'present', live: true },
      { id: 'o3', kind: 'instance', label: '28 more instances', sublabel: 'on this host', step: 3, state: 'group', hiddenConnections: 28 },
      { id: 'route', kind: 'route', label: 'checkout-api', sublabel: 'Route · not shown yet', step: 2, state: 'unavailable', stateLabel: 'Not shown yet' },
    ],
    edges: [
      edge('c1', 'app', 'rel', 'owns'),
      edge('c2', 'rel', 'inst', 'owns'),
      edge('c3', 'rel', 'sib', 'owns'),
      edge('c4', 'inst', 'cfg', 'uses'),
      edge('c5', 'inst', 'db', 'uses'),
      edge('c6', 'inst', 'host', 'runs on'),
      edge('c7', 'host', 'o1', 'runs'),
      edge('c8', 'host', 'o2', 'runs'),
      edge('c9', 'host', 'o3', 'runs'),
      edge('c10', 'route', 'inst', 'selects', { state: 'unavailable' }),
    ],
  };
}

const KIND_KEYS = ['release', 'instance', 'settings', 'credential', 'host', 'route'] as const;

/**
 * A graph of `count` nodes, deterministic: the application in the middle with releases around it, and instances, settings and the rest hanging from them in the proportions of a real neighbourhood, two steps out, with a pill on one
 * node in eight. The same `count` always gives the same graph.
 */
export function generatedGraph(count: number): SampleGraph {
  const nodes: CanvasNode[] = [{ id: 'n0', kind: 'application', label: 'checkout-api', sublabel: 'Application', step: 0, state: 'present', live: true }];
  const edges: CanvasEdge[] = [];
  const inner = Math.max(3, Math.round(Math.sqrt(count) / 2));
  for (let index = 1; index < count; index += 1) {
    const first = index <= inner;
    const parent = first ? 0 : 1 + ((index - 1) % inner);
    const kind = KIND_KEYS[first ? 0 : 1 + (index % (KIND_KEYS.length - 1))] as string;
    nodes.push({
      id: `n${String(index)}`,
      kind,
      label: `${kind}-${(index * 2654435761 % 4294967296).toString(16).slice(0, 7)}`,
      sublabel: index % 3 === 0 ? 'Running' : undefined,
      step: first ? 1 : 2,
      state: index % 17 === 0 ? 'removed' : 'present',
      hiddenConnections: index % 8 === 0 ? 1 + (index % 9) : undefined,
      live: index % 17 !== 0,
    });
    edges.push(edge(`e${String(index)}`, `n${String(parent)}`, `n${String(index)}`, index % 4 === 0 ? 'owns' : undefined));
  }

  return { nodes, edges };
}

/**
 * A centre `c` (an application), `spokes` nodes on ring 1 that hang from it (`s0`, `s1`, ...), and `leaves` nodes on ring 2 that hang from each spoke (`s0l0`, ...). `more` adds leaves to a spoke, `[spoke, count, from]` making `count` leaves of it from number `from`: the same graph a
 * little later, for the examples and the tests of a graph that changes.
 */
export function hubGraph(spokes: number, leaves: number, more: ReadonlyArray<readonly [number, number, number]> = []): SampleGraph {
  const nodes: CanvasNode[] = [{ id: 'c', kind: 'application', label: 'checkout-api', step: 0, state: 'present', live: true }];
  const edges: CanvasEdge[] = [];
  const add = (id: string, kind: string, label: string, step: number, parent: string) => {
    nodes.push({ id, kind, label, step, state: 'present', live: true });
    edges.push(edge(`${parent}>${id}`, parent, id, undefined));
  };

  for (let spoke = 0; spoke < spokes; spoke += 1) {
    add(`s${String(spoke)}`, 'release', `release-${String(spoke)}`, 1, 'c');
    for (let leaf = 0; leaf < leaves; leaf += 1) {
      add(`s${String(spoke)}l${String(leaf)}`, 'instance', `instance-${String(spoke)}-${String(leaf)}`, 2, `s${String(spoke)}`);
    }
  }

  for (const [spoke, count, from] of more) {
    for (let leaf = from; leaf < from + count; leaf += 1) {
      add(`s${String(spoke)}l${String(leaf)}`, 'instance', `instance-${String(spoke)}-${String(leaf)}`, 2, `s${String(spoke)}`);
    }
  }

  return { nodes, edges };
}

/** The graph without the nodes `gone` and the connections of them: the same graph a little later, when they have left. */
export function withoutNodes(graph: SampleGraph, gone: readonly string[]): SampleGraph {
  const out = new Set(gone);
  return { nodes: graph.nodes.filter((node) => !out.has(node.id)), edges: graph.edges.filter((link) => !out.has(link.from) && !out.has(link.to)) };
}

/** A centre and four releases, and the instances `present` names: instance `n` hangs from release `n % 4`. Instances come and go and the rest of the graph is the same, which is what a host that watches a live system sees. */
export function growingGraph(present: readonly number[]): SampleGraph {
  const nodes: CanvasNode[] = [{ id: 'c', kind: 'application', label: 'checkout-api', step: 0, state: 'present', live: true }];
  const edges: CanvasEdge[] = [];
  for (let release = 0; release < 4; release += 1) {
    nodes.push({ id: `r${String(release)}`, kind: 'release', label: `release-${String(release)}`, step: 1, state: 'present', live: true });
    edges.push(edge(`c>r${String(release)}`, 'c', `r${String(release)}`, undefined));
  }

  for (const number of present) {
    nodes.push({ id: `i${String(number)}`, kind: 'instance', label: `instance-${String(number)}`, step: 2, state: 'present', live: true });
    edges.push(edge(`r${String(number % 4)}>i${String(number)}`, `r${String(number % 4)}`, `i${String(number)}`, undefined));
  }

  return { nodes, edges };
}

/** The kinds of the flow samples: a network's parts, and identities, roles and services. */
export const FLOW_KINDS: Readonly<Record<string, GraphKind>> = {
  internet: { label: 'Internet', hue: 'gray', glyph: 'globe' },
  gateway: { label: 'Gateway', hue: 'purple', glyph: 'waypoints' },
  translator: { label: 'Address translator', hue: 'amber', glyph: 'route' },
  balancer: { label: 'Balancer', hue: 'purple', glyph: 'split' },
  host: { label: 'Host', hue: 'amber', glyph: 'server' },
  pool: { label: 'Pool', hue: 'cyan', glyph: 'boxes' },
  store: { label: 'Store', hue: 'blue', glyph: 'database' },
  identity: { label: 'Identity', hue: 'amber', glyph: 'box' },
  role: { label: 'Role', hue: 'red', glyph: 'key-round' },
  service: { label: 'Service', hue: 'green', glyph: 'cloud' },
};

/** A graph with the frames it is drawn in. */
export type FlowGraph = SampleGraph & { readonly groups: readonly GraphGroup[] };

const member = (id: string, kind: string, label: string, sublabel: string | undefined, rest: Partial<CanvasNode> = {}): CanvasNode => ({ id, kind, label, sublabel, step: 1, state: 'present', live: true, ...rest });

/**
 * A network as its topology page draws it, from the internet down: the internet and a transit hub over the network's gateway and the hub's attachment, then the network's two zones as columns, each with a public, a private and a data
 * subnet, and what runs in them. The ranks are given (the tiers of subnets); the frames nest network, zone, subnet.
 */
export function networkGraph(): FlowGraph {
  const zones = ['1a', '1b'] as const;
  const groups: GraphGroup[] = [
    { id: 'net', label: 'prod-main', sublabel: '10.0.0.0/16' },
    ...zones.flatMap((zone, index): GraphGroup[] => [
      { id: `zone-${zone}`, label: `zone-${zone}`, parentId: 'net' },
      { id: `public-${zone}`, label: `prod-public-${zone}`, sublabel: `10.0.${String(index)}.0/24`, parentId: `zone-${zone}`, hue: 'green' },
      { id: `private-${zone}`, label: `prod-private-${zone}`, sublabel: `10.0.${String(16 + index * 16)}.0/20`, parentId: `zone-${zone}`, hue: 'blue' },
      { id: `data-${zone}`, label: `prod-data-${zone}`, sublabel: `10.0.${String(64 + index)}.0/24`, parentId: `zone-${zone}`, hue: 'purple' },
    ]),
  ];
  const nodes: CanvasNode[] = [
    member('internet', 'internet', 'Internet', undefined, { rank: 0 }),
    member('transit', 'gateway', 'core-transit', 'Transit hub', { rank: 0 }),
    member('igw', 'gateway', 'Internet gateway', 'igw-0c41ae79d3', { rank: 1 }),
    member('attach', 'gateway', 'transit-attach', 'subnets 1a · 1b', { rank: 1 }),
    ...zones.flatMap((zone): CanvasNode[] => [
      member(`nat-${zone}`, 'translator', `nat-gw-${zone}`, zone === '1a' ? '54.211.38.9' : '3.231.104.62', { rank: 2, groupId: `public-${zone}` }),
      member(`alb-${zone}`, 'balancer', 'public-alb', zone === '1a' ? '10.0.0.41' : '10.0.1.57', { rank: 2, groupId: `public-${zone}` }),
      member(`nodes-${zone}`, 'pool', 'nodes ×6', 'm6i.2xlarge', { rank: 3, groupId: `private-${zone}` }),
      member(`tasks-${zone}`, 'pool', 'tasks ×8', 'checkout', { rank: 3, groupId: `private-${zone}` }),
      member(`db-${zone}`, 'store', 'orders-db', zone === '1a' ? 'writer' : 'reader', { rank: 4, groupId: `data-${zone}` }),
      member(`cache-${zone}`, 'store', 'orders-sessions', zone === '1a' ? 'primary' : 'replica', { rank: 4, groupId: `data-${zone}` }),
    ]),
    member('bastion', 'host', 'bastion', 't3.small', { rank: 2, groupId: 'public-1a' }),
  ];
  const edges: CanvasEdge[] = [
    edge('in', 'internet', 'igw', '1.84 Gb/s in'),
    edge('hub', 'transit', 'attach', undefined, { directed: false }),
    ...zones.flatMap((zone): CanvasEdge[] => [
      edge(`out-${zone}`, `nat-${zone}`, 'igw', zone === '1a' ? '236 Mb/s out' : '214 Mb/s out'),
      edge(`lb-${zone}`, 'igw', `alb-${zone}`, undefined),
      edge(`serve-${zone}`, `alb-${zone}`, `tasks-${zone}`, undefined),
      edge(`egress-${zone}`, `nodes-${zone}`, `nat-${zone}`, undefined),
      edge(`read-${zone}`, `tasks-${zone}`, `db-${zone}`, undefined),
      edge(`session-${zone}`, `tasks-${zone}`, `cache-${zone}`, undefined),
    ]),
  ];
  return { nodes, edges, groups };
}

/** Who assumes what and reaches what, as a trust map draws it, left to right: identities (with the space they run in), the roles they assume, and the services the roles reach. The ranks come from the connections. */
export function trustGraph(): SampleGraph {
  const identities: ReadonlyArray<readonly [string, string, string]> = [
    ['checkout-api', 'checkout', 'assets'],
    ['payments-worker', 'checkout', 'events'],
    ['cart-service', 'cart', 'sessions'],
    ['orders-api', 'orders', 'orders'],
    ['search-indexer', 'search', 'assets'],
    ['balancer-controller', 'system', 'balancer'],
    ['volume-driver', 'system', 'volumes'],
    ['metrics-agent', 'monitoring', 'metrics'],
    ['dns-sync', 'platform', 'names'],
    ['cert-manager', 'platform', 'names'],
  ];
  const services: ReadonlyArray<readonly [string, string, string]> = [
    ['assets', 'Object store', 'prod-assets'],
    ['events', 'Queue', 'payments-events'],
    ['sessions', 'Table', 'cart-sessions'],
    ['orders', 'Database', 'orders-prod'],
    ['balancer', 'Balancer', 'prod-public'],
    ['volumes', 'Volumes', 'block volumes'],
    ['metrics', 'Metrics', 'logs · metrics'],
    ['names', 'Name zone', 'example.com'],
  ];
  return {
    nodes: [
      ...identities.flatMap(([name, space]): CanvasNode[] => [member(`id-${name}`, 'identity', name, space), member(`role-${name}`, 'role', `${name}-role`, undefined)]),
      ...services.map(([id, label, sublabel]) => member(`svc-${id}`, 'service', label, sublabel)),
    ],
    edges: identities.flatMap(([name, , service]): CanvasEdge[] => [edge(`assume-${name}`, `id-${name}`, `role-${name}`, 'assumes'), edge(`reach-${name}`, `role-${name}`, `svc-${service}`, 'reaches')]),
  };
}
