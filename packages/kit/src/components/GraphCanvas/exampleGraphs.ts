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
export const SAMPLE_NOUNS: GraphNouns = {
  node: { noun: 'resource', plural: 'resources' },
  edge: { noun: 'connection', plural: 'connections' },
};

export type SampleGraph = {
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
};

const edge = (
  id: string,
  from: string,
  to: string,
  label: string | undefined,
  rest: Partial<CanvasEdge> = {},
): CanvasEdge => ({ id, from, to, label, state: 'present', ...rest });

/** The smallest graph: the application, the settings it uses and the release it owns. */
export function basicGraph(): SampleGraph {
  return {
    nodes: [
      {
        id: 'app',
        kind: 'application',
        label: 'checkout-api',
        sublabel: undefined,
        step: 0,
        state: 'present',
        live: true,
      },
      {
        id: 'cfg',
        kind: 'settings',
        label: 'checkout-api-config',
        step: 1,
        state: 'present',
        live: true,
      },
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
      {
        id: 'app',
        kind: 'application',
        label: 'checkout-api',
        sublabel: 'Application',
        step: 0,
        state: 'present',
        live: true,
      },
      {
        id: 'rel',
        kind: 'release',
        label: '…-7f5b9c6d4',
        sublabel: '3 instances',
        step: 1,
        state: 'present',
        live: true,
      },
      {
        id: 'cfg',
        kind: 'settings',
        label: 'checkout-api-config',
        sublabel: 'Last seen Dec 2, 18:12',
        step: 1,
        state: 'last-seen',
        stateLabel: 'Last seen Dec 2, 18:12',
      },
      {
        id: 'miss',
        kind: 'instance',
        label: 'Instances',
        sublabel: 'not observed',
        step: 1,
        state: 'unknown',
        stateLabel: 'Not observed',
      },
      {
        id: 'inst',
        kind: 'instance',
        label: '…-bz8lp',
        sublabel: 'Running',
        step: 2,
        state: 'present',
        hiddenConnections: 2,
        live: true,
      },
      {
        id: 'gone',
        kind: 'instance',
        label: '…-2xk4q',
        sublabel: 'Removed Dec 4',
        step: 2,
        state: 'removed',
        stateLabel: 'Removed Dec 4, 14:24:33',
      },
      {
        id: 'route',
        kind: 'route',
        label: 'checkout-api',
        sublabel: 'Not shown yet',
        step: 1,
        state: 'unavailable',
        stateLabel: 'Not shown yet',
      },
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
      {
        id: 'app',
        kind: 'application',
        label: 'checkout-api',
        sublabel: 'Application',
        step: 0,
        state: 'present',
        live: true,
      },
      {
        id: 'rel-b',
        kind: 'release',
        label: '…-7f5b9c6d4',
        sublabel: '3 instances',
        step: 1,
        state: 'present',
        live: true,
      },
      {
        id: 'rel-a',
        kind: 'release',
        label: '…-6c9d4f7b8',
        sublabel: '0 instances',
        step: 1,
        state: 'present',
        live: true,
      },
      {
        id: 'rel-c',
        kind: 'release',
        label: '…-5b8c7d9f6',
        sublabel: '0 instances',
        step: 1,
        state: 'present',
        live: true,
      },
      {
        id: 'cfg',
        kind: 'settings',
        label: 'checkout-api-config',
        step: 1,
        state: 'present',
        hiddenConnections: 9,
        live: true,
      },
      {
        id: 'db',
        kind: 'credential',
        label: 'checkout-api-db',
        step: 1,
        state: 'present',
        hiddenConnections: 9,
        live: true,
      },
      {
        id: 'i1',
        kind: 'instance',
        label: '…-bz8lp',
        sublabel: 'Running',
        step: 2,
        state: 'present',
        hiddenConnections: 2,
        live: true,
      },
      {
        id: 'i2',
        kind: 'instance',
        label: '…-m4v2r',
        sublabel: 'Running',
        step: 2,
        state: 'present',
        hiddenConnections: 2,
        live: true,
      },
      {
        id: 'i3',
        kind: 'instance',
        label: '…-t6k9x',
        sublabel: 'Running',
        step: 2,
        state: 'present',
        hiddenConnections: 2,
        live: true,
      },
      {
        id: 'g1',
        kind: 'instance',
        label: '…-hq5dn',
        sublabel: 'Removed Dec 4',
        step: 2,
        state: 'removed',
        stateLabel: 'Removed Dec 4, 14:25',
      },
      {
        id: 'g2',
        kind: 'instance',
        label: '…-9wm7t',
        sublabel: 'Removed Dec 4',
        step: 2,
        state: 'removed',
        stateLabel: 'Removed Dec 4, 14:22',
      },
      {
        id: 'g3',
        kind: 'instance',
        label: '…-2xk4q',
        sublabel: 'Removed Dec 4',
        step: 2,
        state: 'removed',
        stateLabel: 'Removed Dec 4, 14:24',
      },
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
  const instances = [
    'checkout-api-59c6776b8b-crhsq',
    'checkout-api-59c6776b8b-spkpr',
    'checkout-api-59c6776b8b-tb7kf',
  ];
  return {
    nodes: [
      {
        id: 'app',
        kind: 'application',
        label: 'checkout-api',
        sublabel: 'Application',
        step: 0,
        state: 'present',
        live: true,
      },
      {
        id: 'rel-b',
        kind: 'release',
        label: 'checkout-api-59c6776b8b',
        sublabel: '3 instances',
        step: 1,
        state: 'present',
        live: true,
      },
      {
        id: 'rel-a',
        kind: 'release',
        label: 'checkout-api-bf88945f4',
        sublabel: '0 instances',
        step: 1,
        state: 'present',
        live: true,
      },
      ...instances.map((label, index): CanvasNode => ({
        id: `i${String(index)}`,
        kind: 'instance',
        label,
        sublabel: 'Running',
        step: 2,
        state: 'present',
        live: true,
      })),
      {
        id: 'cfg',
        kind: 'settings',
        label: 'checkout-config',
        step: 3,
        state: 'present',
        live: true,
      },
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
  const edgeMarks: Readonly<Record<string, CanvasEdge['mark']>> = {
    a1: 'added',
    a5: 'added',
    b1: 'added',
    b2: 'added',
    b3: 'added',
    c1: 'removed',
    c2: 'removed',
    c3: 'removed',
  };
  return {
    nodes: base.nodes.map((node) => ({ ...node, ...marks[node.id] })),
    edges: base.edges.map((item) =>
      edgeMarks[item.id] === undefined ? item : { ...item, mark: edgeMarks[item.id] },
    ),
  };
}

/**
 * A chain of ownership centred on an instance: its release and application on the first ring, the settings and credential it uses and the host it runs on farther out.
 * The last ring shows other instances on that host, and a route that selects the centre is not shown yet.
 */
export function chainGraph(): SampleGraph {
  return {
    nodes: [
      {
        id: 'inst',
        kind: 'instance',
        label: 'checkout-api-7f5b9c6d4-bz8lp',
        sublabel: 'Instance · Running',
        step: 0,
        state: 'present',
        live: true,
      },
      {
        id: 'rel',
        kind: 'release',
        label: '…-7f5b9c6d4',
        sublabel: '3 instances',
        step: 1,
        state: 'present',
        live: true,
      },
      {
        id: 'app',
        kind: 'application',
        label: 'checkout-api',
        sublabel: 'Application',
        step: 1,
        state: 'present',
        live: true,
      },
      {
        id: 'sib',
        kind: 'instance',
        label: '2 other instances',
        sublabel: 'of this release',
        step: 2,
        state: 'group',
        hiddenConnections: 2,
      },
      {
        id: 'cfg',
        kind: 'settings',
        label: 'checkout-api-config',
        sublabel: 'used by 11 others',
        step: 2,
        state: 'present',
        hiddenConnections: 11,
        live: true,
      },
      {
        id: 'db',
        kind: 'credential',
        label: 'checkout-api-db',
        sublabel: 'used by 11 others',
        step: 2,
        state: 'present',
        hiddenConnections: 11,
        live: true,
      },
      {
        id: 'host',
        kind: 'host',
        label: 'ip-10-0-3-17',
        sublabel: 'Host',
        step: 2,
        state: 'present',
        live: true,
      },
      {
        id: 'o1',
        kind: 'instance',
        label: '…-r8x2m',
        sublabel: 'ingest-api',
        step: 3,
        state: 'present',
        live: true,
      },
      {
        id: 'o2',
        kind: 'instance',
        label: '…-t4n6c',
        sublabel: 'payments-worker',
        step: 3,
        state: 'present',
        live: true,
      },
      {
        id: 'o3',
        kind: 'instance',
        label: '28 more instances',
        sublabel: 'on this host',
        step: 3,
        state: 'group',
        hiddenConnections: 28,
      },
      {
        id: 'route',
        kind: 'route',
        label: 'checkout-api',
        sublabel: 'Route · not shown yet',
        step: 2,
        state: 'unavailable',
        stateLabel: 'Not shown yet',
      },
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
  const nodes: CanvasNode[] = [
    {
      id: 'n0',
      kind: 'application',
      label: 'checkout-api',
      sublabel: 'Application',
      step: 0,
      state: 'present',
      live: true,
    },
  ];
  const edges: CanvasEdge[] = [];
  const inner = Math.max(3, Math.round(Math.sqrt(count) / 2));
  for (let index = 1; index < count; index += 1) {
    const first = index <= inner;
    const parent = first ? 0 : 1 + ((index - 1) % inner);
    const kind = KIND_KEYS[first ? 0 : 1 + (index % (KIND_KEYS.length - 1))] as string;
    nodes.push({
      id: `n${String(index)}`,
      kind,
      label: `${kind}-${((index * 2654435761) % 4294967296).toString(16).slice(0, 7)}`,
      sublabel: index % 3 === 0 ? 'Running' : undefined,
      step: first ? 1 : 2,
      state: index % 17 === 0 ? 'removed' : 'present',
      hiddenConnections: index % 8 === 0 ? 1 + (index % 9) : undefined,
      live: index % 17 !== 0,
    });
    edges.push(
      edge(
        `e${String(index)}`,
        `n${String(parent)}`,
        `n${String(index)}`,
        index % 4 === 0 ? 'owns' : undefined,
      ),
    );
  }

  return { nodes, edges };
}

/**
 * A centre `c` (an application), `spokes` nodes on ring 1 that hang from it (`s0`, `s1`, ...), and `leaves` nodes on ring 2 that hang from each spoke (`s0l0`, ...). `more` adds leaves to a spoke, `[spoke, count, from]` making `count` leaves of it from number `from`: the same graph a
 * little later, for the examples and the tests of a graph that changes.
 */
export function hubGraph(
  spokes: number,
  leaves: number,
  more: ReadonlyArray<readonly [number, number, number]> = [],
): SampleGraph {
  const nodes: CanvasNode[] = [
    { id: 'c', kind: 'application', label: 'checkout-api', step: 0, state: 'present', live: true },
  ];
  const edges: CanvasEdge[] = [];
  const add = (id: string, kind: string, label: string, step: number, parent: string) => {
    nodes.push({ id, kind, label, step, state: 'present', live: true });
    edges.push(edge(`${parent}>${id}`, parent, id, undefined));
  };

  for (let spoke = 0; spoke < spokes; spoke += 1) {
    add(`s${String(spoke)}`, 'release', `release-${String(spoke)}`, 1, 'c');
    for (let leaf = 0; leaf < leaves; leaf += 1) {
      add(
        `s${String(spoke)}l${String(leaf)}`,
        'instance',
        `instance-${String(spoke)}-${String(leaf)}`,
        2,
        `s${String(spoke)}`,
      );
    }
  }

  for (const [spoke, count, from] of more) {
    for (let leaf = from; leaf < from + count; leaf += 1) {
      add(
        `s${String(spoke)}l${String(leaf)}`,
        'instance',
        `instance-${String(spoke)}-${String(leaf)}`,
        2,
        `s${String(spoke)}`,
      );
    }
  }

  return { nodes, edges };
}

/** The graph without the nodes `gone` and the connections of them: the same graph a little later, when they have left. */
export function withoutNodes(graph: SampleGraph, gone: readonly string[]): SampleGraph {
  const out = new Set(gone);
  return {
    nodes: graph.nodes.filter((node) => !out.has(node.id)),
    edges: graph.edges.filter((link) => !out.has(link.from) && !out.has(link.to)),
  };
}

/** A centre and four releases, and the instances `present` names: instance `n` hangs from release `n % 4`. Instances come and go and the rest of the graph is the same, which is what a host that watches a live system sees. */
export function growingGraph(present: readonly number[]): SampleGraph {
  const nodes: CanvasNode[] = [
    { id: 'c', kind: 'application', label: 'checkout-api', step: 0, state: 'present', live: true },
  ];
  const edges: CanvasEdge[] = [];
  for (let release = 0; release < 4; release += 1) {
    nodes.push({
      id: `r${String(release)}`,
      kind: 'release',
      label: `release-${String(release)}`,
      step: 1,
      state: 'present',
      live: true,
    });
    edges.push(edge(`c>r${String(release)}`, 'c', `r${String(release)}`, undefined));
  }

  for (const number of present) {
    nodes.push({
      id: `i${String(number)}`,
      kind: 'instance',
      label: `instance-${String(number)}`,
      step: 2,
      state: 'present',
      live: true,
    });
    edges.push(
      edge(
        `r${String(number % 4)}>i${String(number)}`,
        `r${String(number % 4)}`,
        `i${String(number)}`,
        undefined,
      ),
    );
  }

  return { nodes, edges };
}

/** The kinds of the flow samples: applications, the network they run on and the services they reach. */
export const FLOW_KINDS: Readonly<Record<string, GraphKind>> = {
  ...SAMPLE_KINDS,
  task: { label: 'Task', hue: 'blue', glyph: 'file-cog' },
  internet: { label: 'Internet', hue: 'gray', glyph: 'globe' },
  gateway: { label: 'Gateway', hue: 'purple', glyph: 'waypoints' },
  translator: { label: 'Address translator', hue: 'amber', glyph: 'route' },
  balancer: { label: 'Balancer', hue: 'purple', glyph: 'split' },
  pool: { label: 'Pool', hue: 'cyan', glyph: 'boxes' },
  store: { label: 'Store', hue: 'blue', glyph: 'database' },
  identity: { label: 'Identity', hue: 'amber', glyph: 'box' },
  role: { label: 'Role', hue: 'red', glyph: 'key-round' },
  service: { label: 'Service', hue: 'green', glyph: 'cloud' },
};

/** A graph with the frames it is drawn in. */
export type FlowGraph = SampleGraph & { readonly groups: readonly GraphGroup[] };

const member = (
  id: string,
  kind: string,
  label: string,
  sublabel: string | undefined,
  rest: Partial<CanvasNode> = {},
): CanvasNode => ({ id, kind, label, sublabel, step: 1, state: 'present', live: true, ...rest });

const hierarchy = { role: 'hierarchy' } as const;
const flow = { role: 'flow' } as const;
const weakFlow = { role: 'flow', strength: 'weak' } as const;
const placement = { role: 'placement' } as const;
const reference = { role: 'reference' } as const;

const zones = ['1a', '1b'] as const;

function networkGroups(): GraphGroup[] {
  return [
    { id: 'net', label: 'prod-main', sublabel: '10.0.0.0/16' },
    ...zones.flatMap((zone, index): GraphGroup[] => [
      { id: `zone-${zone}`, label: `zone-${zone}`, parentId: 'net' },
      {
        id: `public-${zone}`,
        label: `prod-public-${zone}`,
        sublabel: `10.0.${String(index)}.0/24`,
        parentId: `zone-${zone}`,
        hue: 'green',
      },
      {
        id: `private-${zone}`,
        label: `prod-private-${zone}`,
        sublabel: `10.0.${String(16 + index * 16)}.0/20`,
        parentId: `zone-${zone}`,
        hue: 'blue',
      },
      {
        id: `data-${zone}`,
        label: `prod-data-${zone}`,
        sublabel: `10.0.${String(64 + index)}.0/24`,
        parentId: `zone-${zone}`,
        hue: 'purple',
      },
    ]),
  ];
}

/**
 * A network as its topology page draws it, from the internet down: the internet and a transit hub over the network's gateway and the hub's attachment, then the network's two zones as columns, each with a public, a private and a data
 * subnet, and what runs in them. The subnet tiers are given; the frames nest network, zone, subnet.
 */
export function networkGraph(): FlowGraph {
  const groups = networkGroups();
  const nodes: CanvasNode[] = [
    member('internet', 'internet', 'Internet', undefined, { tier: 0 }),
    member('transit', 'gateway', 'core-transit', 'Transit hub', { tier: 0 }),
    member('igw', 'gateway', 'Internet gateway', 'igw-0c41ae79d3', { tier: 1 }),
    member('attach', 'gateway', 'transit-attach', 'subnets 1a · 1b', { tier: 1 }),
    ...zones.flatMap((zone): CanvasNode[] => [
      member(
        `nat-${zone}`,
        'translator',
        `nat-gw-${zone}`,
        zone === '1a' ? '54.211.38.9' : '3.231.104.62',
        { tier: 2, groupId: `public-${zone}` },
      ),
      member(`alb-${zone}`, 'balancer', 'public-alb', zone === '1a' ? '10.0.0.41' : '10.0.1.57', {
        tier: 2,
        groupId: `public-${zone}`,
      }),
      member(`nodes-${zone}`, 'pool', 'nodes ×6', 'm6i.2xlarge', {
        tier: 3,
        groupId: `private-${zone}`,
      }),
      member(`tasks-${zone}`, 'pool', 'tasks ×8', 'checkout', {
        tier: 3,
        groupId: `private-${zone}`,
      }),
      member(`db-${zone}`, 'store', 'orders-db', zone === '1a' ? 'writer' : 'reader', {
        tier: 4,
        groupId: `data-${zone}`,
      }),
      member(`cache-${zone}`, 'store', 'orders-sessions', zone === '1a' ? 'primary' : 'replica', {
        tier: 4,
        groupId: `data-${zone}`,
      }),
    ]),
    member('bastion', 'host', 'bastion', 't3.small', { tier: 2, groupId: 'public-1a' }),
  ];
  const edges: CanvasEdge[] = [
    edge('in', 'internet', 'igw', '1.84 Gb/s in', flow),
    edge('hub', 'transit', 'attach', undefined, { role: 'placement', directed: false }),
    ...zones.flatMap((zone): CanvasEdge[] => [
      edge(
        `out-${zone}`,
        `nat-${zone}`,
        'igw',
        zone === '1a' ? '236 Mb/s out' : '214 Mb/s out',
        flow,
      ),
      edge(`lb-${zone}`, 'igw', `alb-${zone}`, undefined, flow),
      edge(`serve-${zone}`, `alb-${zone}`, `tasks-${zone}`, undefined, flow),
      edge(`egress-${zone}`, `nodes-${zone}`, `nat-${zone}`, undefined, flow),
      edge(`read-${zone}`, `tasks-${zone}`, `db-${zone}`, undefined, flow),
      edge(`session-${zone}`, `tasks-${zone}`, `cache-${zone}`, undefined, flow),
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
      ...identities.flatMap(([name, space]): CanvasNode[] => [
        member(`id-${name}`, 'identity', name, space),
        member(`role-${name}`, 'role', `${name}-role`, undefined),
      ]),
      ...services.map(([id, label, sublabel]) => member(`svc-${id}`, 'service', label, sublabel)),
    ],
    edges: identities.flatMap(([name, , service]): CanvasEdge[] => [
      edge(`assume-${name}`, `id-${name}`, `role-${name}`, 'assumes', flow),
      edge(`reach-${name}`, `role-${name}`, `svc-${service}`, 'reaches', flow),
    ]),
  };
}

/** One small release at every zoom. Only the entry pill, log dot and two canaries request a form. The drawing folds the rest from the original resources and connections. */
export function nodeFormsGraph(): FlowGraph {
  const groups: GraphGroup[] = [
    { id: 'release', kind: 'ownership', label: 'Checkout', sublabel: 'Revision 42', hue: 'purple' },
    {
      id: 'checks',
      kind: 'scope',
      label: 'Receipt checks',
      parentId: 'release',
      collapsed: true,
      hue: 'blue',
    },
  ];
  const release = { groupId: 'release' };
  const nodes = [
    member('entry', 'route', 'HTTPS', undefined, { ...release, form: 'pill' }),
    member('checkout', 'application', 'checkout-api', 'Production', {
      ...release,
      step: 0,
      activity: 'attention',
      stateLabel: 'One canary failed',
    }),
    member('flags', 'settings', 'flags', undefined, release),
    member('token', 'credential', 'token', undefined, release),
    member('canary-a', 'instance', 'checkout-authorisation-canary-7d9f-m8tz', 'Canary · East', {
      ...release,
      form: 'card',
      activity: 'healthy',
      stateLabel: 'Ready',
    }),
    member('canary-b', 'instance', 'checkout-authorisation-canary-7d9f-x2kq', 'Canary · West', {
      ...release,
      form: 'card',
      activity: 'error',
      stateLabel: 'Failed to start',
    }),
    member('logs', 'store', 'Logs', undefined, { ...release, form: 'dot', activity: 'healthy' }),
    member('verify', 'task', 'verify-receipts', undefined, {
      groupId: 'checks',
      activity: 'progress',
    }),
    member('report', 'store', 'receipt-report', undefined, {
      groupId: 'checks',
      activity: 'healthy',
    }),
    member('archive', 'store', 'receipt-archive', undefined, {
      groupId: 'checks',
      activity: 'healthy',
    }),
  ];
  const edges = [
    edge('serve', 'entry', 'checkout', '443', flow),
    edge('read', 'checkout', 'flags', 'reads', reference),
    edge('authenticate', 'checkout', 'token', 'uses', reference),
    edge('trial-a', 'checkout', 'canary-a', 'runs', hierarchy),
    edge('trial-b', 'checkout', 'canary-b', 'runs', hierarchy),
    edge('write', 'checkout', 'logs', 'writes', flow),
    edge('check', 'checkout', 'verify', 'starts', hierarchy),
    edge('result', 'verify', 'report', 'writes', flow),
    edge('retain', 'report', 'archive', 'copies to', flow),
  ];
  for (let index = 1; index <= 12; index += 1) {
    const id = `checkout-live-${String(index).padStart(2, '0')}`;
    nodes.push(
      member(id, 'instance', id, 'Production', {
        ...release,
        activity: index === 12 ? 'progress' : 'healthy',
      }),
    );
    edges.push(edge(`runs-${id}`, 'checkout', id, 'runs', hierarchy));
  }

  return { nodes, edges, groups };
}

/** One release, three views of the same members: two owners and their pools, the route to the API, and nine instances on three hosts. The upgrade task runs separately. */
function checkoutRelease(): FlowGraph {
  const groups: GraphGroup[] = [
    { id: 'checkout', label: 'Checkout', sublabel: 'Release · revision 14' },
    { id: 'upgrade', label: 'Pre-upgrade', parentId: 'checkout' },
    { id: 'east-a', label: 'us-east-1a', parentId: 'checkout' },
    { id: 'host-a', label: 'node-a', parentId: 'east-a' },
    { id: 'host-c', label: 'node-c', parentId: 'east-a' },
    { id: 'east-b', label: 'us-east-1b', parentId: 'checkout' },
    { id: 'host-b', label: 'node-b', parentId: 'east-b' },
  ];
  const nodes = [
    member('shop', 'route', 'shop', 'shop.example.com', { groupId: 'checkout', tier: 0 }),
    member('service', 'service', 'api', 'Port 8080', { groupId: 'checkout', tier: 1 }),
    member('api', 'application', 'api', '5 of 6 ready', { groupId: 'checkout', tier: 0 }),
    member('worker', 'application', 'worker', '3 of 3 ready', { groupId: 'checkout', tier: 0 }),
    member('config', 'settings', 'api-config', undefined, { groupId: 'checkout' }),
    member('identity', 'identity', 'api', 'Runtime identity', { groupId: 'checkout' }),
    member('tls', 'credential', 'api-tls', undefined, { groupId: 'checkout' }),
    member('scaling', 'settings', 'api-scaling', '3 to 10 instances', { groupId: 'checkout' }),
    member('api-7d9f', 'pool', 'api-7d9f', '5 of 6 ready', { groupId: 'checkout', tier: 1 }),
    member('worker-5c8b', 'pool', 'worker-5c8b', '3 of 3 ready', { groupId: 'checkout', tier: 1 }),
    member('migrate', 'task', 'db-migrate', '1 of 1 succeeded', { groupId: 'upgrade', tier: 0 }),
    member('migrate-x8k2p', 'instance', 'db-migrate-x8k2p', 'Completed', {
      groupId: 'upgrade',
      tier: 1,
    }),
  ];
  const edges = [
    edge('route', 'shop', 'service', '443', flow),
    edge('api-pool', 'api', 'api-7d9f', 'owns', hierarchy),
    edge('worker-pool', 'worker', 'worker-5c8b', 'owns', hierarchy),
    edge('migration', 'migrate', 'migrate-x8k2p', 'owns', hierarchy),
    ...['config', 'identity', 'tls', 'scaling'].map((id) =>
      edge(`uses-${id}`, 'api', id, 'uses', reference),
    ),
  ];
  const hosts = ['host-a', 'host-c', 'host-b'];
  const instances = (pool: string, suffixes: readonly string[], serves: boolean, ready: number) => {
    for (const [index, suffix] of suffixes.entries()) {
      const id = `${pool}-${suffix}`;
      const groupId = hosts[index % hosts.length];
      const isReady = index < ready;
      nodes.push(
        member(id, 'instance', id, isReady ? 'Running' : undefined, {
          groupId,
          tier: 2,
          activity: isReady ? 'healthy' : 'error',
          reason: isReady ? undefined : 'Restarting · 14 restarts',
        }),
      );
      edges.push(edge(`owns-${id}`, pool, id, 'owns', hierarchy));
      if (serves) {
        edges.push(edge(`selects-${id}`, 'service', id, isReady ? '8080' : 'Not ready', weakFlow));
      }
    }
  };

  instances('api-7d9f', ['c4pw', 'm8tz', 'h5jl', 's3qr', 'q9rd', 'x2kq'], true, 5);
  instances('worker-5c8b', ['k2d', 'p9s', 'zt4'], false, 3);
  return { nodes, edges, groups };
}

const AREAS = [
  'payments',
  'ingest',
  'checkout',
  'catalog',
  'search',
  'billing',
  'auth',
  'notifications',
  'media',
  'logging',
  'tracing',
  'models',
  'analytics',
  'batch',
  'staging-a',
  'staging-b',
  'tools',
  'monitoring',
  'vault',
  'certificates',
  'routing',
  'traffic',
  'delivery',
  'names',
  'platform',
];
const WORKLOADS = [
  ['api', 5],
  ['worker', 3],
  ['ledger', 6],
  ['index', 4],
  ['sync', 2],
] as const;

/**
 * Each application has a pool, service, settings, credential and host. The pools vary in size, averaging four instances on the clusters. Four links per application and four per instance give 120 and 500 links.
 * The large release spreads its extra instances evenly across the same families. Only the first two areas have trouble. Members and links are never pre-folded.
 */
function fleet(frame: GraphGroup, areas: number, workloads: number, count: number): FlowGraph {
  const nodes: CanvasNode[] = [];
  const edges: CanvasEdge[] = [];
  const groups = [frame];
  const families = areas * workloads;
  const extra = count - 10 * families;
  const perFamily = Math.floor(extra / families);
  const remainder = extra % families;
  for (let area = 0; area < areas; area += 1) {
    const groupId = AREAS.at(area)!;
    groups.push({ id: groupId, label: groupId, parentId: frame.id });
    for (let slot = 0; slot < workloads; slot += 1) {
      const [role, base] = WORKLOADS.at(slot)!;
      const family = area * workloads + slot;
      const size = base + perFamily + Number(family < remainder);
      const name = `${groupId}-${role}`;
      const pool = `${name}-r31`;
      const service = `service-${family}`;
      const config = `${name}-config`;
      const credential = `${name}-db`;
      const host = `host-${family}`;
      nodes.push(
        member(name, 'application', name, `Revision 31 · ${size} instances`, { groupId }),
        member(pool, 'pool', pool, undefined, { groupId }),
        member(service, 'service', name, 'Port 8080', { groupId }),
        member(config, 'settings', config, undefined, { groupId }),
        member(credential, 'credential', credential, undefined, { groupId }),
        member(host, 'host', host, undefined, { groupId }),
      );
      edges.push(
        edge(`owns-${pool}`, name, pool, 'owns', hierarchy),
        edge(`uses-${config}`, name, config, 'uses', reference),
        edge(`uses-${credential}`, name, credential, 'uses', reference),
        edge(`calls-${name}`, name, `service-${(family + 1) % families}`, 'calls', flow),
      );
      for (let replica = 0; replica < size; replica += 1) {
        const id = `${pool}-${replica}`;
        const troubled = area < 2 && slot === 0 && replica === 0;
        const activity = !troubled ? 'healthy' : area === 0 ? 'error' : 'attention';
        nodes.push(
          member(
            id,
            'instance',
            id,
            !troubled ? 'Running' : area === 0 ? 'Memory limit exceeded' : 'Waiting for capacity',
            { groupId, activity },
          ),
        );
        edges.push(
          edge(`owns-${id}`, pool, id, 'owns', hierarchy),
          edge(`selects-${id}`, service, id, 'selects', weakFlow),
          edge(`runs-${id}`, id, `host-${(family + replica) % families}`, 'runs on', placement),
          edge(`auth-${id}`, id, credential, 'uses', reference),
        );
      }
    }
  }

  return { nodes, edges, groups };
}

/** The orders and inventory services call each other. Three distinct requests share the path from the gateway to orders. The other branches are outside the failure path. */
function dependencies(): FlowGraph {
  const degraded = { activity: 'attention' } as const;
  return {
    groups: [],
    nodes: [
      member('web', 'service', 'web', undefined, { ...degraded, reason: 'Orders failing' }),
      member('gateway', 'gateway', 'api-gateway', undefined, {
        ...degraded,
        reason: 'Orders failing',
      }),
      member('orders', 'service', 'orders', undefined, {
        ...degraded,
        reason: 'Store unreachable',
      }),
      member('inventory', 'service', 'inventory', undefined, {
        ...degraded,
        reason: 'Orders failing',
      }),
      member('payments', 'service', 'payments', undefined),
      member('catalog', 'service', 'catalog', undefined),
      member('search', 'service', 'search', undefined),
      member('orders-db', 'store', 'orders-db', 'Connection refused', { activity: 'error' }),
      member('events', 'store', 'order-events', 'Event stream'),
      member('payments-db', 'store', 'payments-db', 'Database'),
      member('processor', 'service', 'Payment processor', 'External'),
      member('catalog-db', 'store', 'catalog-db', 'Database'),
      member('cache', 'store', 'catalog-cache', 'Cache'),
      member('index', 'store', 'search-index', 'Search index'),
    ],
    edges: [
      edge('entry', 'web', 'gateway', 'calls', flow),
      ...['create', 'read', 'cancel'].map((action) =>
        edge(action, 'gateway', 'orders', action, flow),
      ),
      ...['payments', 'catalog', 'search'].map((id) =>
        edge(`calls-${id}`, 'gateway', id, 'calls', flow),
      ),
      edge('reserve', 'orders', 'inventory', 'reserve', flow),
      edge('confirm', 'inventory', 'orders', 'confirm', flow),
      edge('persist', 'orders', 'orders-db', 'writes', flow),
      edge('publish', 'orders', 'events', 'publishes', flow),
      edge('settle', 'payments', 'payments-db', 'writes', flow),
      edge('pay', 'payments', 'processor', 'charges', flow),
      edge('load', 'catalog', 'catalog-db', 'reads', flow),
      edge('cache', 'catalog', 'cache', 'uses', flow),
      edge('find', 'search', 'index', 'queries', flow),
    ],
  };
}

/** A request split between two zones, with five individual hosts, an egress path and a blocked read from the replica. */
function networkPath(): FlowGraph {
  const nodes = [
    member('internet', 'internet', 'Internet', '0.0.0.0/0', { tier: 0 }),
    member('dns', 'route', 'shop.example.com', 'Alias', { tier: 0 }),
    member('igw', 'gateway', 'Internet gateway', undefined, { tier: 1, groupId: 'net' }),
    member('lb', 'balancer', 'shop-public', undefined, { tier: 2, groupId: 'public-1a' }),
    member('nat', 'translator', 'shop-egress', undefined, { tier: 2, groupId: 'public-1b' }),
    member('db-1a', 'store', 'orders-db', 'Primary', { tier: 4, groupId: 'data-1a' }),
    member('db-1b', 'store', 'orders-db-replica', 'Read replica', { tier: 4, groupId: 'data-1b' }),
  ];
  const edges = [
    edge('in', 'internet', 'igw', '443', flow),
    edge('lookup', 'internet', 'dns', 'DNS', flow),
    edge('balance', 'igw', 'lb', '443', flow),
    edge('egress', 'nat', 'igw', 'egress', flow),
    edge('replicate', 'db-1a', 'db-1b', 'replicates', flow),
  ];
  for (const zone of zones) {
    const blocked = zone === '1b';
    for (let i = 0; i < (blocked ? 2 : 3); i += 1) {
      const id = `shop-${zone}-${i}`;
      nodes.push(
        member(id, 'host', id, blocked ? undefined : 'Ready', {
          tier: 3,
          groupId: `private-${zone}`,
          activity: blocked ? 'attention' : 'healthy',
          reason: blocked ? 'Cannot reach replica' : undefined,
        }),
      );
      edges.push(
        edge(`serve-${id}`, 'lb', id, '8080', flow),
        edge(`read-${id}`, id, `db-${zone}`, blocked ? '5432 blocked' : '5432', flow),
        edge(`out-${id}`, 'nat', id, 'provides egress', flow),
      );
    }
  }

  return { nodes, edges, groups: networkGroups() };
}

/** Plain inputs shared by the flow examples, tests and bench. Make only the graph requested by the caller; the parts page mounts every example. */
export const graphScenarios = {
  release: checkoutRelease,
  cluster60: () => fleet({ id: 'cluster', label: 'prod-us-east' }, 3, 2, 60),
  cluster250: () => fleet({ id: 'cluster', label: 'prod-us-east' }, 5, 5, 250),
  release4096: () =>
    fleet({ id: 'release', label: 'Storefront', sublabel: 'Release · revision 31' }, 25, 5, 4096),
  dependencies,
  networkPath,
} as const;
