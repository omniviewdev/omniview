import { isStatusRole } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { graphVisuals } from './hints.fixtures';
import { ghostOf, graphAttributes, graphHintAttributes, graphLenses, sceneOf, withGhost, type GraphLens, type ReadNeighbourhood, type ReadNode, type SceneOptions } from './index';

const target = { provider: 'example', type: 'unit' };
const options: SceneOptions = {
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: (type) => type,
  words: { relationship: (type) => type, stateLabel: (state) => state },
  liveStatus: true,
  isStatusRole,
};
const facts = { status: 'Needs review', statusRole: 'attention', zone: 'west' };

function unit(id: string, attributes: NonNullable<ReadNode['attributes']> = facts, type = target.type): ReadNode {
  const address = { ...target, type, id, authority: 'local', scope: [] };
  return {
    resource: { pluginID: target.provider, route: { connection: 'local' }, reference: { address }, addressKey: id },
    depth: 0,
    state: 'live',
    unresolved: false,
    attributes,
  };
}

function read(...nodes: ReadNode[]): ReadNeighbourhood {
  return {
    nodes,
    edges: nodes.slice(1).map((_, index) => ({ source: 0, target: index + 1, type: 'links', from: '1', to: '' })),
    coverage: { unobserved: [] },
    truncation: { truncated: false, causes: [] },
  };
}

const lens: GraphLens = {
  ...graphLenses.ownership,
  groupBy: [{ by: 'fact', name: 'status' }, { by: 'fact', name: 'zone' }],
  boundaries: [{ by: 'fact', name: 'statusRole' }],
};
const visuals = graphVisuals([[target, { types: [
  { target, when: [{ field: 'statusRole', op: 'present' }], tier: 3 },
  { target, groupBy: { fact: 'status' }, chips: [{ fact: 'status' }, { fact: 'statusRole' }, { fact: 'zone' }] },
] }]]);

describe('live status from the neighbourhood', () => {
  it('keeps the exact word and takes the role only from its own checked fact', () => {
    const label = 'Waiting / étape 2';
    for (const role of ['healthy', 'running', 'progress', 'attention', 'error', 'stopped', 'info']) {
      const scene = sceneOf(read(unit('a', { status: label, statusRole: role })), options);
      expect(scene.nodes[0]?.status).toStrictEqual({ label, role });
    }
    for (const role of [undefined, 'Healthy', 'unknown', 'toString', true, ['healthy']]) {
      const scene = sceneOf(read(unit('a', { status: 'healthy', statusRole: role })), options);
      expect(scene.nodes[0]?.status).toStrictEqual({ label: 'healthy' });
    }
    expect(sceneOf(read(unit('a', { status: label })), options).nodes[0]?.status).toStrictEqual({ label });
    expect(sceneOf(read(unit('a')), { ...options, isStatusRole: undefined }).nodes[0]?.status).toStrictEqual({ label: facts.status });
  });

  it('does not invent a label from a role, a name, inherited facts or untyped values', () => {
    const inherited = Object.create(facts) as Record<string, unknown>;
    for (const attributes of [{}, inherited, { statusRole: 'healthy' }, { status: '  ', statusRole: 'error' }, { status: true }, { status: facts }]) {
      const scene = sceneOf(read(unit('healthy', attributes)), options);
      expect(scene.nodes[0]).not.toHaveProperty('status');
    }
  });

  it('reserves both fields for opt-in, even when a lens or visual also names them', () => {
    const neighbourhood = read(unit('a'));
    expect(graphAttributes(lens, false)).toEqual(['zone']);
    expect(graphHintAttributes(lens, false, neighbourhood, visuals)).toEqual(['zone']);
    expect(graphHintAttributes(lens, true, neighbourhood, visuals)).toEqual(['status', 'statusRole', 'zone']);
    const names = Array.from({ length: 17 }, (_, index) => `status.${index}`);
    const full: GraphLens = { ...lens, boundaries: names.map((name) => ({ by: 'fact', name })) };
    expect(graphAttributes(full, false)).toEqual(['zone', ...names.slice(0, 15)]);
    expect(graphAttributes(full, true)).toEqual(['status', 'statusRole', 'zone', ...names.slice(0, 13)]);
  });

  it('does not read cached status through a selector, chip, frame or boundary after opt-out', () => {
    const attributes = {
      get status(): string { throw new Error('read status while off'); },
      get statusRole(): string { throw new Error('read role while off'); },
      zone: 'west',
    };
    for (const liveStatus of [false, undefined]) {
      const scene = sceneOf(read(unit('a', attributes)), { ...options, liveStatus, lens, graphVisuals: visuals });
      expect(scene.nodes[0]).not.toHaveProperty('status');
      expect(scene.nodes[0]).not.toHaveProperty('tier');
      expect(scene.nodes[0]?.chips).toEqual([{ id: 'zone', text: 'west' }]);
      expect(scene.groups.map((group) => group.label)).toEqual(['west']);
      expect(scene.boundaries).toEqual([]);
      expect(scene.byId.get('a')?.attributes).toEqual({ zone: 'west' });
    }
  });

  it('keeps marks off unavailable, hidden, replaced and last-known resources', () => {
    const neighbourhood = read(
      unit('centre'),
      { ...unit('private'), stub: { plugin: target.provider, type: target.type } },
      { ...unit('unknown'), unresolved: true },
      { ...unit('old'), state: 'historical' },
      { ...unit('gone'), state: 'removed' },
      { ...unit('empty'), state: '' },
      unit('stale', facts, 'unobserved'),
      unit('hidden', facts, 'hidden'),
    );
    const coverage = { unobserved: [{ type: 'unobserved', scope: '' }] };
    const scene = sceneOf({ ...neighbourhood, coverage }, { ...options, hiddenKinds: new Set(['hidden']) });
    expect(scene.nodes.filter((node) => node.status).map((node) => node.id)).toEqual(['centre']);
    expect(scene.byId.has('private')).toBe(false);
    for (const id of ['unknown', 'old', 'gone', 'empty', 'stale', 'hidden']) {
      expect(scene.byId.get(id)?.attributes?.['status']).toBeUndefined();
      expect(scene.byId.get(id)?.attributes?.['statusRole']).toBeUndefined();
    }
    const last = sceneOf({ ...read(unit('centre', facts, 'unobserved'), unit('other')), coverage }, options);
    expect(last.nodes.some((node) => node.status)).toBe(false);
  });

  it('withholds removed and unknown comparison rows even when the earlier answer called them live', () => {
    const scene = sceneOf(read(unit('current'), unit('earlier'), unit('uncertain')), {
      ...options,
      layout: 'flow',
      graphVisuals: visuals,
      marks: { nodes: new Map([['earlier', 'removed'] as const]), edges: new Map(), unknown: new Set(['uncertain']) },
    });
    expect(scene.nodes.find((node) => node.id === 'current')?.status).toEqual({ label: facts.status, role: facts.statusRole });
    for (const id of ['earlier', 'uncertain']) {
      const node = scene.nodes.find((candidate) => candidate.id === id);
      expect(node).not.toHaveProperty('status');
      expect(node?.chips).toEqual([{ id: 'zone', text: 'west' }]);
      expect(scene.byId.get(id)?.attributes).toEqual({ zone: facts.zone });
    }
  });

  it('retains other projected facts on a removal ghost, never its old live word, role or status chips', () => {
    const active = sceneOf(read(unit('a')), { ...options, layout: 'flow', graphVisuals: visuals });
    const ghost = ghostOf(active, 'a');
    if (!ghost) {
      throw new Error('Missing original node');
    }
    const gone = withGhost(sceneOf(read(), options), ghost, options.words);
    expect(gone.nodes[0]).not.toHaveProperty('status');
    expect(gone.nodes[0]?.chips).toEqual([{ id: 'zone', text: 'west' }]);
    expect(gone.byId.get('a')?.attributes).toEqual({ zone: 'west' });
    expect(active.nodes[0]?.status).toEqual({ label: facts.status, role: facts.statusRole });
    expect(active.byId.get('a')?.attributes).toBe(facts);
  });
});
