import { formatUnit, isStatusRole } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import {
  graphVisuals,
  pgoGraph,
  pgoKindName,
  pgoRead,
  pgoReadWith,
  pgoVisuals,
} from './hints.fixtures';
import {
  graphHintAttributes,
  graphLensChoices,
  graphLenses,
  sceneOf,
  type GraphLens,
  type ReadNode,
  type Scene,
  type SceneOptions,
} from './index';
import type { GraphTypeHint } from '../visuals/types';

const options: SceneOptions = {
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: pgoKindName,
  words: { relationship: (type) => type, stateLabel: (state) => state },
  formatUnit,
};
const flow: SceneOptions = { ...options, layout: 'flow' };
const [cluster, pod, job] = pgoGraph.types;
const [replicates] = pgoGraph.relations;
const replication = pgoRead.edges.find(({ type }) => type === replicates.type);

function nodeIn(scene: Scene, name: string) {
  const node = scene.nodes.find(({ label }) => label === name);
  if (node === undefined) {
    throw new Error(`Missing node: ${name}`);
  }

  return node;
}

function edgeIn(scene: Scene, name: string) {
  const edge = scene.edges.find(({ label }) => label === name);
  if (edge === undefined) {
    throw new Error(`Missing relationship: ${name}`);
  }

  return edge;
}

function recordOf(name: string): ReadNode {
  const node = pgoRead.nodes.find(({ resource }) => resource.reference?.address.id === name);
  if (node === undefined) {
    throw new Error(`Missing fixture record: ${name}`);
  }

  return node;
}

function groupOf(scene: Scene, name: string) {
  const { groupId } = nodeIn(scene, name);
  return scene.groups.find(({ id }) => id === groupId)?.label;
}

describe('the operator neighbourhood in the public graph scene', () => {
  it('keeps ordinary visuals equivalent to no reader, and keeps hints out of rings', () => {
    const plain = sceneOf(pgoRead, flow);
    const glyphs = graphVisuals(pgoGraph.types.map(({ target }) => [target] as const));
    expect(sceneOf(pgoRead, { ...flow, graphVisuals: glyphs })).toEqual(plain);
    expect(edgeIn(plain, replicates.type)).toMatchObject({ role: 'reference' });
    expect(plain.groups).toEqual([]);

    expect(sceneOf(pgoRead, { ...options, graphVisuals: pgoVisuals() })).toEqual(
      sceneOf(pgoRead, options),
    );
  });

  it('places the matched Pods and backup Jobs without influencing the unrelated Pod', () => {
    const recorded = { ...flow, recordedStatus: true };
    const plain = sceneOf(pgoRead, recorded);
    const scene = sceneOf(pgoRead, { ...recorded, graphVisuals: pgoVisuals() });
    const primary = nodeIn(scene, 'orders-0');
    const replica = nodeIn(scene, 'orders-1');
    const unrelated = nodeIn(scene, 'orders-2');
    const backups = ['orders-backup-1', 'orders-backup-2'].map((name) => nodeIn(scene, name));

    expect([nodeIn(scene, 'orders'), primary, replica, ...backups].map(({ tier }) => tier)).toEqual(
      [0, 2, 2, 3, 3],
    );
    expect(backups.map(({ fold }) => fold?.stackAt)).toEqual([2, 2]);
    expect(groupOf(scene, primary.label)).toBe('primary');
    expect(groupOf(scene, replica.label)).toBe('replica');
    expect(unrelated.tier).toBe(nodeIn(plain, unrelated.label).tier);
    expect(unrelated.groupId).toBeUndefined();
    expect(unrelated.chips ?? []).toEqual([]);

    expect(primary.chips?.map(({ text }) => text)).toEqual(['primary', '1 s']);
    expect(primary.chips?.[1]?.tone).not.toBe('warning');
    expect(replica.chips).toMatchObject([{ text: 'replica' }, { text: '1.3 s', tone: 'warning' }]);
    expect(replica.activity).toBe(nodeIn(plain, replica.label).activity);
    expect(replica).not.toHaveProperty('status');
    const heldReplica = recordOf(replica.label);
    expect(scene.byId.get(replica.id)?.resource).toBe(heldReplica.resource);
    expect(scene.byId.get(replica.id)?.attributes).toEqual(heldReplica.attributes);
  });

  it.each([
    { first: 'source', from: 'orders-0', to: 'orders-1' },
    { first: 'target', from: 'orders-1', to: 'orders-0' },
  ] as const)(
    'draws replication with $first first but preserves the original inspector edge',
    ({ first, from, to }) => {
      const scene = sceneOf(pgoRead, {
        ...flow,
        graphVisuals: pgoVisuals([{ ...replicates, first }]),
      });
      const edge = edgeIn(scene, replicates.type);

      expect(edge).toMatchObject({
        role: 'flow',
        from: nodeIn(scene, from).id,
        to: nodeIn(scene, to).id,
      });
      expect(edge.id).toBe(edgeIn(sceneOf(pgoRead, flow), replicates.type).id);
      expect(scene.edgeById.get(edge.id)).toMatchObject({
        source: nodeIn(scene, 'orders-0').id,
        target: nodeIn(scene, 'orders-1').id,
        edge: replication,
      });
    },
  );

  it('refuses to change a core relationship role or direction', () => {
    const scene = sceneOf(pgoRead, {
      ...flow,
      graphVisuals: pgoVisuals([{ type: 'owns', role: 'flow', first: 'target' }, replicates]),
    });
    const ownership = scene.edges.filter(({ label }) => label === 'owns');

    expect(ownership.map(({ to }) => to).sort()).toEqual(
      ['orders-0', 'orders-1', 'orders-backup-1', 'orders-backup-2']
        .map((name) => nodeIn(scene, name).id)
        .sort(),
    );
    for (const edge of ownership) {
      expect(edge).toMatchObject({ role: 'hierarchy', from: scene.centreId });
    }
  });

  describe('the line of a type', () => {
    const [, podHint] = pgoGraph.types;
    const lined = (...entries: ReadonlyArray<Partial<GraphTypeHint>>) =>
      graphVisuals([
        [cluster.target],
        [pod.target, { types: entries.map((entry) => ({ target: podHint.target, ...entry })) }],
      ]);
    const drawn = (visuals: ReturnType<typeof lined>, over: Partial<SceneOptions> = {}) =>
      sceneOf(pgoRead, { ...flow, ...over, graphVisuals: visuals }).edges;
    const primary = [{ field: 'pgo.role', op: 'eq', value: 'primary' }] as const;

    it('colours what begins at a matched resource, with its meaning, and no line that ends there', () => {
      const edges = drawn(lined({ when: primary, line: { tone: 'orange', label: 'Writes' } }));
      for (const edge of edges) {
        const begins = edge.label === replicates.type;
        expect([edge.tone, edge.meaning]).toEqual(
          begins ? ['orange', 'Writes'] : [undefined, undefined],
        );
      }
      expect(edges.some(({ tone }) => tone !== undefined)).toBe(true);
    });

    it('is the first that matches, and only of the relationships it names', () => {
      const first = { when: primary, line: { tone: 'orange', label: 'Writes' } } as const;
      const [edge] = drawn(lined(first, { line: { tone: 'teal', label: 'Any' } })).filter(
        ({ label }) => label === replicates.type,
      );
      expect(edge).toMatchObject({ tone: 'orange', meaning: 'Writes' });
      for (const [relations, tone] of [
        [[replicates.type], 'orange'],
        [['uses'], undefined],
      ] as const) {
        const [only] = drawn(lined({ line: { ...first.line, relations } })).filter(
          ({ label }) => label === replicates.type,
        );
        expect(only?.tone).toBe(tone);
      }
    });

    it('is, for each relationship, of the first matching entry that covers it', () => {
      const line = (tone: 'orange' | 'teal' | 'pink', ...relations: readonly string[]) => ({
        when: primary,
        line: { tone, label: tone, ...(relations.length === 0 ? {} : { relations }) },
      });
      const toneOf = (...entries: ReadonlyArray<Partial<GraphTypeHint>>) =>
        drawn(lined(...entries)).find(({ label }) => label === replicates.type)?.tone;
      expect(toneOf(line('orange', 'uses'), line('teal', replicates.type), line('pink'))).toBe(
        'teal',
      );
      expect(toneOf(line('orange', 'uses'), line('pink'), line('teal', replicates.type))).toBe(
        'pink',
      );
      expect(toneOf(line('orange', 'uses'))).toBeUndefined();
    });

    it('stays with the resource it begins at when the relation is drawn the other way round', () => {
      const visuals = graphVisuals([
        [cluster.target, { relations: [{ ...replicates, first: 'target' }] }],
        [
          pod.target,
          {
            relations: [{ ...replicates, first: 'target' }],
            types: [{ target: pod.target, when: primary, line: { tone: 'orange', label: 'W' } }],
          },
        ],
      ]);
      const [edge] = drawn(visuals).filter(({ label }) => label === replicates.type);
      expect(edge?.tone).toBe('orange');
    });

    it('is plain in rings and for a resource with no recorded facts, and its facts are asked for', () => {
      const visuals = lined({ when: primary, line: { tone: 'orange', label: 'Writes' } });
      expect(drawn(visuals, { layout: 'rings' }).every(({ tone }) => tone === undefined)).toBe(
        true,
      );
      const bare = {
        ...pgoRead,
        nodes: pgoRead.nodes.map(({ attributes: _facts, ...node }) => node),
      };
      expect(
        sceneOf(bare, { ...flow, graphVisuals: visuals }).edges.every(
          ({ tone }) => tone === undefined,
        ),
      ).toBe(true);
      expect(graphHintAttributes(undefined, false, bare, visuals)).toEqual(['pgo.role']);
    });
  });

  it('does not use a relationship declaration available only through a withheld node', () => {
    const owner = recordOf('orders');
    const withheld: ReadNode = {
      ...owner,
      resource: { ...owner.resource, reference: null, addressKey: '' },
      stub: { plugin: 'pgo', type: cluster.target.type },
    };
    const read = {
      ...pgoRead,
      nodes: [{ ...recordOf('orders-0'), depth: 0 }, recordOf('orders-1'), withheld],
      edges: [
        { type: replicates.type, source: 0, target: 1, from: '1000', to: '' },
        { type: 'owns', source: 2, target: 0, from: '1000', to: '' },
      ],
    };
    const scene = sceneOf(read, { ...flow, graphVisuals: pgoVisuals() });

    expect(scene.nodes.map(({ label }) => label).sort()).toEqual(['orders-0', 'orders-1']);
    expect(edgeIn(scene, replicates.type)).toMatchObject({ role: 'reference' });
  });

  it.each([
    { role: 'writer', modes: ['read', 'stream'], match: true },
    { role: 'reader', modes: ['read', 'stream'], match: false },
    { role: 'writer', modes: ['read'], match: false },
  ])('requires all recorded selectors: role=$role modes=$modes', ({ role, modes, match }) => {
    const markedPod = recordOf('orders-0');
    const read = {
      ...pgoRead,
      nodes: pgoRead.nodes.map((node) =>
        node === markedPod
          ? {
              ...node,
              attributes: { ...node.attributes, 'pgo.settings': { role }, 'pgo.modes': modes },
            }
          : node,
      ),
    };
    const graph = graphVisuals([
      [
        pod.target,
        {
          types: [
            {
              ...pod,
              when: [
                ...pod.when,
                { field: 'pgo.settings', key: 'role', op: 'eq', value: 'writer' },
                { field: 'pgo.modes', op: 'in', values: ['stream'] },
              ],
              form: 'dot',
            },
          ],
        },
      ],
    ]);
    const scene = sceneOf(read, { ...flow, graphVisuals: graph });

    expect(nodeIn(scene, 'orders-0').form === 'dot').toBe(match);
  });

  it('uses hinted tiers for lane names while lens and personal choices take precedence', () => {
    const lens: GraphLens = {
      ...graphLenses.ownership,
      lanes: true,
      direction: 'down',
      fold: { dock: false, stackAt: 5 },
      relations: ['owns', 'uses'],
    };
    const visualOptions = { ...flow, lens, graphVisuals: pgoVisuals() };
    const scene = sceneOf(pgoRead, visualOptions);

    expect(scene.direction).toBe('down');
    expect(scene.lanes).toEqual([
      { tier: 0, label: 'PostgresCluster' },
      { tier: 1, label: 'Pod' },
      { tier: 2, label: 'Pod' },
      { tier: 3, label: 'Job' },
    ]);
    expect(groupOf(scene, 'orders-0')).toBe('data');
    expect(nodeIn(scene, 'orders-backup-1').fold).toMatchObject({ dock: false, stackAt: 5 });
    expect(scene.edges.some(({ label }) => label === replicates.type)).toBe(false);

    const personal = sceneOf(pgoRead, {
      ...visualOptions,
      groupBy: [],
      fold: { dock: true, stackAt: 6 },
    });
    expect(personal.groups).toEqual([]);
    expect(nodeIn(personal, 'orders-backup-1').fold).toMatchObject({ dock: true, stackAt: 6 });
  });

  it('does not place a spine child before its parent even when its hint asks for an earlier lane', () => {
    const graph = graphVisuals([
      [cluster.target, { types: [{ ...cluster, tier: 4 }] }],
      [pod.target, { types: [{ ...pod, tier: 1 }] }],
    ]);
    const scene = sceneOf(pgoRead, {
      ...flow,
      lens: { ...graphLenses.ownership, lanes: true },
      graphVisuals: graph,
    });

    expect(nodeIn(scene, 'orders').tier).toBe(4);
    expect(nodeIn(scene, 'orders-0').tier).toBeGreaterThanOrEqual(4);
  });

  it('keeps fallback lanes in spine order when a relationship draws its target first', () => {
    const replica = recordOf('orders-1');
    const read = {
      ...pgoRead,
      nodes: pgoRead.nodes.map((node) => (node === replica ? { ...node, depth: 2 } : node)),
      edges: pgoRead.edges.filter(
        ({ type, target }) => type !== 'owns' || pgoRead.nodes[target] !== replica,
      ),
    };
    const laneOptions: SceneOptions = {
      ...flow,
      lens: { ...graphLenses.traffic, relations: 'all' },
    };
    const plain = sceneOf(read, laneOptions);
    expect([nodeIn(plain, 'orders-0').tier, nodeIn(plain, 'orders-1').tier]).toEqual([1, 2]);

    const graph = graphVisuals([
      [cluster.target, { relations: [{ ...replicates, first: 'target' }] }],
    ]);
    const scene = sceneOf(read, { ...laneOptions, graphVisuals: graph });
    const drawnFirst = nodeIn(scene, 'orders-1');
    const drawnSecond = nodeIn(scene, 'orders-0');

    expect(edgeIn(scene, replicates.type)).toMatchObject({
      from: drawnFirst.id,
      to: drawnSecond.id,
      role: 'flow',
    });
    expect(drawnSecond.tier).toBeGreaterThanOrEqual(drawnFirst.tier ?? Infinity);
  });

  it('offers a pack lens only when its owner supplies the centre type', () => {
    const lens: GraphLens = {
      ...graphLenses.dependencies,
      id: 'pgo.replication',
      label: 'Replication',
    };
    const visuals = pgoVisuals(pgoGraph.relations, [lens]);
    const foreign = { ...pgoRead, nodes: [recordOf('orders-0')], edges: [] };

    expect(graphLensChoices(pgoRead, visuals)).toContainEqual(lens);
    expect(graphLensChoices(foreign, visuals)).not.toContainEqual(lens);
    expect(graphLensChoices(pgoRead)).not.toContainEqual(lens);
  });
});

describe('facts requested for the graph scene', () => {
  it('asks for operator facts on the re-read, but never draws a missing chip', () => {
    const visuals = pgoVisuals();
    const optionsWithVisuals = { ...flow, graphVisuals: visuals, liveStatus: true, isStatusRole };
    const initial = graphHintAttributes(undefined, true, undefined, visuals);
    expect(initial).toEqual(['status', 'statusRole']);
    const firstRead = pgoReadWith(initial);
    expect(nodeIn(sceneOf(firstRead, optionsWithVisuals), 'orders-1').chips ?? []).toEqual([]);

    const requested = graphHintAttributes(undefined, true, firstRead, visuals);
    expect(requested).toEqual(['status', 'statusRole', 'pgo.cluster', 'pgo.role', 'pgo.lagMs']);
    expect(graphHintAttributes(undefined, true, firstRead)).toEqual(initial);
    const partial = sceneOf(
      pgoReadWith(requested.filter((fact) => fact !== 'pgo.lagMs')),
      optionsWithVisuals,
    );
    expect(nodeIn(partial, 'orders-1').chips?.map(({ text }) => text)).toEqual(['replica']);
    const complete = sceneOf(pgoReadWith(requested), optionsWithVisuals);
    expect(nodeIn(complete, 'orders-1').chips?.map(({ text }) => text)).toEqual([
      'replica',
      '1.3 s',
    ]);
    expect(nodeIn(complete, 'orders-1').status).toEqual({
      label: recordOf('orders-1').attributes?.['status'],
      role: 'healthy',
    });
  });

  it('deduplicates requested facts and keeps their priority and declaration order at the 16-fact limit', () => {
    const lens: GraphLens = {
      ...graphLenses.ownership,
      groupBy: [{ by: 'fact', name: 'environment' }],
      boundaries: [
        { by: 'fact', name: 'account' },
        { by: 'fact', name: 'environment' },
      ],
    };
    const chips = (...facts: string[]) => facts.map((fact) => ({ fact }));
    const visuals = graphVisuals([
      [
        cluster.target,
        {
          types: [
            {
              ...cluster,
              chips: chips('pgo.settingZ', 'pgo.settingA', 'pgo.settingB', 'pgo.settingC'),
            },
          ],
        },
      ],
      [
        pod.target,
        { types: [{ ...pod, chips: [...pod.chips, ...chips('pgo.podZ', 'pgo.podA')] }] },
      ],
      [
        job.target,
        {
          types: [
            { ...job, chips: chips('pgo.backupZ', 'pgo.backupA', 'pgo.backupB', 'pgo.backupC') },
          ],
        },
      ],
    ]);

    // The lens's frames replace the types' own grouping, so the fact a type groups by (`pgo.role`) is no longer asked for as a grouping: only as the chip it also is.
    expect(graphHintAttributes(lens, true, pgoRead, visuals)).toEqual([
      'status',
      'statusRole',
      'environment',
      'account',
      'pgo.cluster',
      'pgo.backupZ',
      'pgo.backupA',
      'pgo.backupB',
      'pgo.backupC',
      'pgo.role',
      'pgo.lagMs',
      'pgo.podZ',
      'pgo.podA',
      'pgo.settingZ',
      'pgo.settingA',
      'pgo.settingB',
    ]);
  });
});
