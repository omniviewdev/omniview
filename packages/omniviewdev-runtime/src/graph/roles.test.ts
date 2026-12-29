import { describe, expect, it } from 'vitest';
import {
  graphLenses,
  sceneOf,
  type ReadEdge,
  type ReadNeighbourhood,
  type ReadNode,
  type SceneOptions,
} from './index';

const options: SceneOptions = {
  lens: graphLenses.dependencies,
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: (type) => type,
  words: { relationship: () => 'connected', stateLabel: (state) => state },
};

function node(id: string, depth: number): ReadNode {
  const address = { provider: 'acme', authority: 'prod', type: 'resources', scope: [], id };
  return {
    resource: {
      pluginID: 'acme',
      route: { connection: 'prod' },
      reference: { address },
      addressKey: JSON.stringify([
        'omniview.address.v1',
        address.provider,
        address.authority,
        address.type,
        [],
        id,
      ]),
    },
    depth,
    state: 'live',
    unresolved: false,
  };
}

// The cases name the actual meaning of the normalised endpoints, not their order in the read.
const relationships = [
  { type: 'owns', source: 'release', target: 'deployment', role: 'hierarchy', first: 'release' },
  {
    type: 'manages',
    source: 'controller',
    target: 'worker',
    role: 'hierarchy',
    first: 'controller',
  },
  { type: 'exposes', source: 'ingress', target: 'service', role: 'flow', first: 'ingress' },
  { type: 'selects', source: 'service', target: 'pod', role: 'flow', first: 'service' },
  { type: 'backed_by', source: 'volume', target: 'disk', role: 'flow', first: 'volume' },
  { type: 'runs_on', source: 'pod', target: 'host', role: 'placement', first: 'host' },
  { type: 'member_of', source: 'worker', target: 'pool', role: 'placement', first: 'pool' },
  { type: 'uses', source: 'app', target: 'config', role: 'reference', first: 'app' },
  {
    type: 'authenticates_with',
    source: 'app',
    target: 'credential',
    role: 'reference',
    first: 'app',
  },
  {
    type: 'issued_by',
    source: 'credential',
    target: 'issuer',
    role: 'reference',
    first: 'credential',
  },
  {
    type: 'same_resource',
    source: 'remote-host',
    target: 'local-host',
    role: 'reference',
    first: 'remote-host',
  },
  { type: 'acme.owns', source: 'report', target: 'audit-log', role: 'reference', first: 'report' },
] as const;

function readOf(source: ReadNode, target: ReadNode, edge: ReadEdge): ReadNeighbourhood {
  return {
    nodes: [target, source],
    edges: [edge],
    coverage: { unobserved: [] },
    truncation: { truncated: false, causes: [] },
  };
}

describe('relationship roles in the public scene', () => {
  it.each(relationships)(
    'draws $type as $role with $first first, without changing the inspector edge',
    ({ type, source, target, role, first }) => {
      const from = node(source, -1);
      const to = node(target, 0);
      const sourceId = from.resource.addressKey;
      const targetId = to.resource.addressKey;
      const id = JSON.stringify([type, sourceId, targetId, '1000']);
      // The hub has already swapped inverse edges. Its storage sense must not swap them again.
      const senses: readonly NonNullable<ReadEdge['sense']>[] =
        type === 'same_resource' ? ['symmetric'] : ['forward', 'inverse'];
      for (const sense of senses) {
        const edge: ReadEdge = {
          source: 1,
          target: 0,
          type,
          from: '1000',
          to: '',
          sense,
          origin: 'stored',
        };
        const scene = sceneOf(readOf(from, to, edge), {
          ...options,
          marks: { nodes: new Map(), edges: new Map([[id, 'changed'] as const]) },
        });
        expect(scene.edges).toEqual([
          expect.objectContaining({
            id,
            role,
            from: first === source ? sourceId : targetId,
            to: first === source ? targetId : sourceId,
            mark: 'changed',
          }),
        ]);
        expect(scene.edgeById.get(id)).toEqual({ id, source: sourceId, target: targetId, edge });
      }
    },
  );

  it('keeps a keyed same-resource link undirected and retains its evidence for the inspector', () => {
    const source = node('remote-host', -1);
    const target = node('local-host', 0);
    const edge: ReadEdge = {
      source: 1,
      target: 0,
      type: 'same_resource',
      from: '1100',
      to: '',
      sense: 'symmetric',
      origin: 'keys',
      via: {
        kind: 'asset.serial',
        rule: 'match-hosts',
        strength: 'weak',
        value: '',
        with: { kind: 'asset.rack', value: '' },
      },
    };
    const scene = sceneOf(readOf(source, target, edge), options);
    const id = JSON.stringify([
      'same_resource',
      source.resource.addressKey,
      target.resource.addressKey,
      '1100',
    ]);
    expect(scene.edges).toEqual([
      expect.objectContaining({ id, directed: false, equivalent: true, strength: 'weak' }),
    ]);
    expect(scene.edgeById.get(id)?.edge).toMatchObject({
      sense: 'symmetric',
      origin: 'keys',
      via: edge.via,
    });
  });
});
