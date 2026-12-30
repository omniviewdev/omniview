import { addressKey } from '../resource/v2/addressKey';
import { typeVisualKey } from '../visuals/keys';
import type {
  GraphHints,
  GraphRelationHint,
  GraphTypeHint,
  VisualReader,
  VisualStyle,
} from '../visuals/types';
import type { GraphLens, ReadEdge, ReadNeighbourhood, ReadNode } from './index';

export const pgoGraph = {
  relations: [{ type: 'pgo.replicates', role: 'flow', first: 'source' }],
  types: [
    { target: { provider: 'pgo', type: 'pgo::v1::PostgresCluster' }, tier: 0 },
    {
      target: { provider: 'kubernetes', type: 'core::v1::Pod' },
      when: [{ field: 'pgo.cluster', op: 'present' }],
      tier: 2,
      groupBy: { fact: 'pgo.role' },
      chips: [
        { fact: 'pgo.role' },
        { fact: 'pgo.lagMs', format: 'duration', attentionAbove: 1000 },
      ],
    },
    {
      target: { provider: 'kubernetes', type: 'batch::v1::Job' },
      when: [{ field: 'pgo.cluster', op: 'present' }],
      tier: 3,
      fold: { atLeast: 2 },
    },
  ],
  lenses: [],
} as const satisfies GraphHints;

const [cluster, pod, job] = pgoGraph.types;

export const pgoKindName = (type: string): string => {
  switch (type) {
    case cluster.target.type:
      return 'PostgresCluster';
    case pod.target.type:
      return 'Pod';
    case job.target.type:
      return 'Job';
    default:
      return type;
  }
};

export function graphVisuals(
  entries: ReadonlyArray<readonly [GraphTypeHint['target'], GraphHints?]>,
): Pick<VisualReader, 'get'> {
  const styles = new Map<string, VisualStyle>(
    entries.map(
      ([{ provider, type }, graph], index) =>
        [
          typeVisualKey(provider, type),
          { id: index + 1, icon: 'box', ...(graph === undefined ? {} : { graph }) },
        ] as const,
    ),
  );
  return { get: (key) => styles.get(key) };
}

export function pgoVisuals(
  relations: readonly GraphRelationHint[] = pgoGraph.relations,
  lenses: readonly GraphLens[] = pgoGraph.lenses,
): Pick<VisualReader, 'get'> {
  return graphVisuals([
    [cluster.target, { relations, types: [cluster], lenses }],
    [pod.target, { types: [pod] }],
    [job.target, { types: [job] }],
  ]);
}

function node(
  target: GraphTypeHint['target'],
  id: string,
  depth: number,
  attributes: NonNullable<ReadNode['attributes']>,
): ReadNode {
  const address = {
    ...target,
    authority: 'prod',
    scope: [{ dimension: 'namespace', value: 'data' }],
    id,
  };
  const key = addressKey(address);
  if (key === undefined) {
    throw new Error(`Invalid fixture address: ${id}`);
  }

  return {
    resource: {
      pluginID: target.provider,
      route: { connection: 'prod' },
      reference: { address },
      addressKey: key,
    },
    depth,
    state: 'live',
    unresolved: false,
    attributes,
  };
}

const nodes = [
  node(cluster.target, 'orders', 0, { status: 'Available', statusRole: 'healthy' }),
  node(job.target, 'orders-backup-1', 1, { 'pgo.cluster': 'orders' }),
  node(job.target, 'orders-backup-2', 1, { 'pgo.cluster': 'orders' }),
  node(pod.target, 'orders-1', 1, {
    status: 'Ready',
    statusRole: 'healthy',
    'pgo.cluster': 'orders',
    'pgo.role': 'replica',
    'pgo.lagMs': 1250,
  }),
  node(pod.target, 'orders-0', 1, {
    status: 'Ready',
    statusRole: 'healthy',
    'pgo.cluster': 'orders',
    'pgo.role': 'primary',
    'pgo.lagMs': 1000,
  }),
  // The name and label are not the operator's recorded cluster fact.
  node(pod.target, 'orders-2', 1, {
    status: 'Ready',
    statusRole: 'healthy',
    labels: { 'pgo.cluster': 'orders' },
    'pgo.role': 'replica',
    'pgo.lagMs': 1250,
  }),
];

const indexByName = new Map(
  nodes.map(({ resource }, index) => [resource.reference?.address.id, index]),
);

function edge(
  type: string,
  source: string,
  target: string,
  evidence?: Pick<ReadEdge, 'sense' | 'attributes'>,
): ReadEdge {
  const sourceIndex = indexByName.get(source);
  const targetIndex = indexByName.get(target);
  if (sourceIndex === undefined || targetIndex === undefined) {
    throw new Error(`Unknown fixture relationship endpoint: ${source} → ${target}`);
  }

  return {
    type,
    source: sourceIndex,
    target: targetIndex,
    from: '1000',
    to: '',
    origin: 'stored',
    ...evidence,
  };
}

export const pgoRead: ReadNeighbourhood = {
  nodes,
  edges: [
    edge('owns', 'orders', 'orders-0'),
    edge('owns', 'orders', 'orders-1'),
    edge('owns', 'orders', 'orders-backup-1'),
    edge('owns', 'orders', 'orders-backup-2'),
    edge('uses', 'orders', 'orders-2'),
    edge('pgo.replicates', 'orders-0', 'orders-1', {
      sense: 'inverse',
      attributes: { mode: 'streaming' },
    }),
  ],
  coverage: { unobserved: [] },
  truncation: { truncated: false, causes: [] },
};

/** Project the fixture like a neighbourhood read: unrequested facts are absent. */
export function pgoReadWith(names: readonly string[]): ReadNeighbourhood {
  const asked = new Set(names);
  return {
    ...pgoRead,
    nodes: pgoRead.nodes.map((held) => ({
      ...held,
      attributes: Object.fromEntries(
        Object.entries(held.attributes ?? {}).filter(([name]) => asked.has(name)),
      ),
    })),
  };
}
