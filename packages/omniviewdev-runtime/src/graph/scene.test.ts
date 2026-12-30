import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { graphLenses, type GraphLens } from './lenses';
import type {
  ReadEdge,
  ReadNeighbourhood,
  ReadNode,
  ReadNodeState,
  ReadPopulation,
  ReadResource,
} from './read';
import {
  ghostOf,
  hueOf,
  idOfEdge,
  sceneOf,
  withGhost,
  type Scene,
  type SceneOptions,
  type SceneWords,
} from './scene';

// The words of a test: what the host says, so that a scene is the one the host drew before this module moved here.
const LINE_WORDS: Readonly<Record<string, string>> = {
  owns: 'owns',
  runs_on: 'runs on',
  uses: 'uses',
};
const WORDS: SceneWords = {
  relationship: (type) => LINE_WORDS[type] ?? type.replaceAll('_', ' '),
  stateLabel: (state, unobserved, unresolved) => {
    if (unresolved) {
      return 'Only referenced';
    }

    if (unobserved) {
      return state === 'live' ? 'Last known' : 'Last known, removed';
    }

    return state === 'historical' ? 'Replaced since' : 'Removed';
  },
};

const key = (type: string, id: string, scope: ReadonlyArray<readonly [string, string]>): string =>
  JSON.stringify(['omniview.address.v1', 'acme', 'north-authority', type, scope, id]);

const resource = (
  type: string,
  id: string,
  scope: ReadonlyArray<readonly [string, string]> = [],
): ReadResource => ({
  pluginID: 'acme',
  route: { connection: 'north' },
  reference: {
    address: {
      provider: 'acme',
      authority: 'north-authority',
      type,
      scope: scope.map(([dimension, value]) => ({ dimension, value })),
      id,
    },
  },
  addressKey: key(type, id, scope),
});

const node = (
  type: string,
  id: string,
  depth: number,
  state: ReadNodeState = 'live',
  scope: ReadonlyArray<readonly [string, string]> = [],
  unresolved = false,
): ReadNode => ({ resource: resource(type, id, scope), depth, state, unresolved });

const edge = (source: number, target: number, type = 'owns', from = '1000', to = ''): ReadEdge => ({
  source,
  target,
  type,
  from,
  to,
});

const neighbourhood = (
  nodes: readonly ReadNode[],
  edges: readonly ReadEdge[] = [],
  unobserved: readonly ReadPopulation[] = [],
): ReadNeighbourhood => ({
  nodes,
  edges,
  coverage: { unobserved },
  truncation: { truncated: false, causes: [] },
});

// A widget at the centre; the sprockets it owns below it, one of them gone now; an owner above it; a gadget it uses. Edges read from their source to their target, in the sense of their relationship.
const OWNER = node('assemblies', 'line-1', -1);
const CENTRE = node('widgets', 'w1', 0, 'live', [['region', 'checkout']]);
const LIVE = node('sprockets', 's-live', 1, 'live', [['region', 'checkout']]);
const GONE = node('sprockets', 's-gone', 1, 'removed', [['region', 'checkout']]);
const REPLACED = node('sprockets', 's-replaced', 1, 'historical');
const GADGET = node('gadgets', 'g1', 1);
const FAR = node('sprockets', 's-far', 2);

const READ = neighbourhood(
  [CENTRE, OWNER, LIVE, GONE, REPLACED, GADGET, FAR],
  [
    edge(1, 0, 'owns'),
    edge(0, 2, 'owns'),
    edge(0, 3, 'owns', '1000', '5000'),
    edge(0, 4, 'owns'),
    edge(0, 5, 'uses'),
    edge(2, 6, 'owns'),
  ],
);

const options = (overrides: Partial<SceneOptions> = {}): SceneOptions => ({
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: (type) => type.toUpperCase(),
  words: WORDS,
  ...overrides,
});

describe('a neighbourhood as a scene', () => {
  const scene = sceneOf(READ, options());

  it('centres on the first node and puts every other on the ring of its distance, up or down', () => {
    expect(scene.centreId).toBe(scene.nodes.find((candidate) => candidate.label === 'w1')?.id);
    const rings = Object.fromEntries(
      scene.nodes.map((candidate) => [candidate.label, candidate.step]),
    );
    expect(rings).toEqual({
      w1: 0,
      'line-1': 1,
      's-live': 1,
      's-gone': 1,
      's-replaced': 1,
      g1: 1,
      's-far': 2,
    });
    expect(scene.steps).toBe(2);
  });

  it('draws each relationship from its source to its target, with the word it has in that sense', () => {
    const ids = new Map(scene.nodes.map((candidate) => [candidate.id, candidate.label]));
    const lines = scene.edges
      .map((line) => `${ids.get(line.from) ?? '?'} ${line.label ?? ''} ${ids.get(line.to) ?? '?'}`)
      .sort();
    expect(lines).toEqual([
      'line-1 owns w1',
      's-live owns s-far',
      'w1 owns s-gone',
      'w1 owns s-live',
      'w1 owns s-replaced',
      'w1 uses g1',
    ]);
  });

  it('says where a resource is in its sublabel, and how a resource that is gone stands in its state and its name, never in a second line of words', () => {
    const by = Object.fromEntries(scene.nodes.map((candidate) => [candidate.label, candidate]));
    expect(by.w1).toMatchObject({
      state: 'present',
      sublabel: 'checkout',
      stateLabel: undefined,
      live: true,
    });
    expect(by['s-gone']).toMatchObject({ state: 'removed', stateLabel: 'Removed', live: false });
    expect(by['s-replaced']).toMatchObject({ state: 'removed', live: false });
    expect(by['s-replaced']?.stateLabel).toBe('Replaced since');
    expect(by.g1?.sublabel).toBeUndefined();
    for (const candidate of scene.nodes) {
      expect(
        candidate.sublabel === undefined || /^[a-z0-9=,-]+$/i.test(candidate.sublabel),
        `${candidate.label}: ${candidate.sublabel ?? ''}`,
      ).toBe(true);
    }
  });

  it('draws a relationship that has ended as removed, and one that is current as present', () => {
    const ended = scene.edges.find((line) => line.state === 'removed');
    expect(ended).toBeDefined();
    expect(scene.edges.filter((line) => line.state === 'present')).toHaveLength(5);
  });

  it('asks for the visual of each kind through the host’s key for its type, and draws the kit’s box until the store has one', () => {
    expect(scene.nodes[0]?.visual).toMatchObject({
      type: `type:acme/${scene.nodes[0]?.kind ?? ''}`,
      fallback: 'box',
    });
    expect(typeof scene.nodes[0]?.visual?.visual).toBe('string');
  });

  it('names each kind in the person’s words and gives it a hue that is the same every time', () => {
    expect(scene.kinds.widgets).toEqual({ label: 'WIDGETS', hue: hueOf('widgets'), glyph: 'box' });
    expect(hueOf('widgets')).toBe(hueOf('widgets'));
    expect(['blue', 'green', 'amber', 'purple', 'cyan']).toContain(hueOf('anything'));
  });

  it('counts what was read, in the filters, whatever is drawn', () => {
    expect(scene.read).toEqual({ resources: 7, relationships: 6 });
    expect(scene.shown).toEqual({ resources: 7, relationships: 6 });
    expect(scene.kindFacets.map((facet) => [facet.id, facet.count])).toEqual([
      ['assemblies', 1],
      ['gadgets', 1],
      ['sprockets', 4],
      ['widgets', 1],
    ]);
    expect(scene.relationshipFacets.map((facet) => [facet.id, facet.label, facet.count])).toEqual([
      ['owns', 'owns', 5],
      ['uses', 'uses', 1],
    ]);
  });

  it('says a relationship in the words it is given, and a type those words do not know as its own token', () => {
    const said = sceneOf(neighbourhood([CENTRE, LIVE], [edge(0, 1, 'runs_on')]), options());
    expect(said.edges[0]?.label).toBe('runs on');
    expect(
      sceneOf(
        neighbourhood([CENTRE, LIVE], [edge(0, 1, 'hosts_for')]),
        options({ words: { ...WORDS, relationship: (type) => `<${type}>` } }),
      ).edges[0]?.label,
    ).toBe('<hosts_for>');
  });
});

describe('a resource that was not observed', () => {
  it('is drawn as last seen, with its connections, whatever else is true of it', () => {
    const read = neighbourhood(
      [CENTRE, LIVE, GONE],
      [edge(0, 1), edge(0, 2)],
      [{ type: 'sprockets', scope: 'region=checkout' }],
    );
    const scene = sceneOf(read, options());
    const by = Object.fromEntries(scene.nodes.map((candidate) => [candidate.label, candidate]));
    expect(by.w1?.state).toBe('present');
    expect(by['s-live']?.state).toBe('last-seen');
    expect(by['s-gone']?.state).toBe('last-seen');
    expect(by['s-gone']?.stateLabel).toBe('Last known, removed');
    expect(scene.edges.every((line) => line.state === 'last-seen')).toBe(true);
    expect(scene.centreUnobserved).toBe(false);
  });

  it('says when the centre itself is the one that was not observed', () => {
    const scene = sceneOf(neighbourhood([CENTRE], [], [{ type: 'widgets', scope: '' }]), options());
    expect(scene.centreUnobserved).toBe(true);
  });
});

describe('a resource that only a relationship names', () => {
  const REFERRED = node('sprockets', 's-named', 1, 'removed', [['region', 'checkout']], true);
  const scene = sceneOf(
    neighbourhood([CENTRE, REFERRED, LIVE], [edge(0, 1), edge(0, 2)]),
    options(),
  );
  const by = Object.fromEntries(scene.nodes.map((candidate) => [candidate.label, candidate]));

  it('is drawn as a resource that is only referenced and not recorded, by that name and never as one that existed or was removed', () => {
    expect(by['s-named']?.state).toBe('unknown');
    expect(by['s-named']?.stateLabel).toBe('Only referenced');
    expect(by['s-live']?.state).toBe('present');
  });

  it('says how its name stands now, which is all there is to say of it', () => {
    const there = sceneOf(
      neighbourhood([CENTRE, node('sprockets', 's-named', 1, 'live', [], true)], [edge(0, 1)]),
      options(),
    );
    expect(there.nodes.find((candidate) => candidate.label === 's-named')?.stateLabel).toBe(
      'Only referenced',
    );
    expect(there.nodes.find((candidate) => candidate.label === 's-named')).toMatchObject({
      state: 'unknown',
      live: true,
    });
  });

  it('is kept for the inspector as unresolved, so that nothing is read of it', () => {
    expect(scene.byId.get(by['s-named']?.id ?? '')).toMatchObject({
      unresolved: true,
      state: 'removed',
    });
    expect(scene.byId.get(by['s-live']?.id ?? '')).toMatchObject({ unresolved: false });
  });

  it('is not drawn as last seen when its population was not observed either: no state was ever read of it', () => {
    const read = neighbourhood(
      [CENTRE, REFERRED],
      [edge(0, 1)],
      [{ type: 'sprockets', scope: 'region=checkout' }],
    );
    expect(
      sceneOf(read, options()).nodes.find((candidate) => candidate.label === 's-named')?.state,
    ).toBe('unknown');
  });
});

describe('a node whose state the model leaves empty', () => {
  it('is read as one that is not live', () => {
    const unset: ReadNode = { ...LIVE, state: '' };
    const scene = sceneOf(neighbourhood([CENTRE, unset], [edge(0, 1)]), options());

    expect(scene.nodes.find((candidate) => candidate.label === 's-live')).toMatchObject({
      state: 'removed',
      stateLabel: 'Removed',
      live: false,
    });
    expect(
      scene.byId.get(scene.nodes.find((candidate) => candidate.label === 's-live')?.id ?? '')
        ?.state,
    ).toBe('removed');
  });
});

describe('a resource the caller may not read', () => {
  const STUB: ReadNode = {
    resource: { pluginID: 'other', route: { connection: '' }, addressKey: '' },
    depth: 1,
    state: 'live',
    unresolved: false,
    stub: { plugin: 'other', type: 'gizmos' },
  };
  const SHOWN = (): SceneOptions => options({ words: { ...WORDS, stub: 'Not readable' } });
  const stubOf = (scene: Scene) => scene.nodes.find((candidate) => scene.stubs.has(candidate.id));
  const link = (strength = 'strong'): ReadEdge => ({
    ...edge(0, 1, 'uses'),
    origin: 'keys',
    via: { kind: 'account', value: '', rule: 'shared', strength },
  });

  it('is not in the scene of a page that gives no words for it, and neither is the relationship that reaches it: the scene is as it was', () => {
    const scene = sceneOf(
      neighbourhood([CENTRE, STUB, LIVE], [edge(0, 1, 'uses'), edge(0, 2)]),
      options(),
    );

    expect(scene.nodes.map((candidate) => candidate.label)).toEqual(['w1', 's-live']);
    expect(scene.edges.map((line) => line.label)).toEqual(['owns']);
    expect(scene.read).toEqual({ resources: 2, relationships: 1 });
    expect(scene.byId.size).toBe(2);
    expect(scene.stubs.size).toBe(0);
  });

  it('is a node of its own for a page that gives the words: the kind, the mark of the plugin’s kind, no name, no place, no activity, and nothing to open', () => {
    const scene = sceneOf(neighbourhood([CENTRE, STUB, LIVE], [link(), edge(0, 2)]), SHOWN());
    const stub = stubOf(scene);

    expect(scene.nodes.map((candidate) => candidate.label)).toEqual(['w1', 's-live', 'GIZMOS']);
    expect(stub).toEqual({
      id: expect.any(String),
      kind: 'gizmos',
      label: 'GIZMOS',
      sublabel: undefined,
      step: 1,
      state: 'unknown',
      stateLabel: 'Not readable',
      live: false,
      visual: { type: 'type:other/gizmos', fallback: 'box' },
    });
    expect(scene.kinds.gizmos).toMatchObject({ label: 'GIZMOS' });
  });

  it('is never a resource: it has no reference, no entry among the resources the page holds, and no place among the counts of what was read', () => {
    const scene = sceneOf(neighbourhood([CENTRE, STUB, LIVE], [link(), edge(0, 2)]), SHOWN());
    const id = stubOf(scene)?.id ?? '';

    expect(scene.byId.has(id)).toBe(false);
    expect(scene.byId.size).toBe(2);
    expect(scene.stubs.get(id)).toEqual({ id, plugin: 'other', type: 'gizmos', depth: 1 });
    expect(scene.read).toEqual({ resources: 2, relationships: 2 });
    expect(scene.shown).toEqual({ resources: 2, relationships: 2 });
    expect(scene.kindFacets.map((facet) => facet.id)).toEqual(['sprockets', 'widgets']);
  });

  it('is named by what can be seen of it, never by its place in the read: a resource that comes before it in the next read moves neither its id nor its line', () => {
    const near = neighbourhood([CENTRE, STUB], [link()]);
    const later = neighbourhood(
      [CENTRE, GADGET, STUB],
      [edge(0, 1, 'uses'), { ...link(), target: 2 }],
    );
    const [first, second] = [sceneOf(near, SHOWN()), sceneOf(later, SHOWN())];

    expect(stubOf(second)?.id).toBe(stubOf(first)?.id);
    expect(second.edges.find((line) => line.to === stubOf(second)?.id)?.id).toBe(
      first.edges[0]?.id,
    );
  });

  it('is two nodes when two links of different rules reach it, and an identity that the hub never repeats is numbered so that no two share an id', () => {
    const two = sceneOf(
      neighbourhood(
        [CENTRE, STUB, STUB],
        [
          link(),
          {
            ...link(),
            target: 2,
            via: { kind: 'account', value: '', rule: 'other-rule', strength: 'strong' },
          },
        ],
      ),
      SHOWN(),
    );
    expect(two.stubs.size).toBe(2);

    const same = sceneOf(
      neighbourhood([CENTRE, STUB, STUB], [link(), { ...link(), target: 2 }]),
      SHOWN(),
    );
    expect(same.stubs.size).toBe(2);
    expect(new Set(same.nodes.map(({ id }) => id)).size).toBe(same.nodes.length);
  });

  it('is joined to what reaches it: a relationship that reaches only a stub is drawn', () => {
    const scene = sceneOf(neighbourhood([CENTRE, STUB], [link()]), SHOWN());
    const id = stubOf(scene)?.id;

    expect(scene.edges).toEqual([
      expect.objectContaining({ from: scene.centreId, to: id, label: 'uses' }),
    ]);
    expect(scene.edgeById.get(scene.edges[0]?.id ?? '')).toMatchObject({
      source: scene.centreId,
      target: id,
    });
  });

  it('is left out with its kind, and with the relationship that alone reaches it, as a resource is', () => {
    const read = neighbourhood([CENTRE, STUB], [link()]);

    expect(
      sceneOf(
        read,
        options({ hiddenKinds: new Set(['gizmos']), words: { ...WORDS, stub: 'Not readable' } }),
      ).nodes.map((candidate) => candidate.label),
    ).toEqual(['w1']);
    const unrelated = sceneOf(
      read,
      options({
        hiddenRelationships: new Set(['uses']),
        words: { ...WORDS, stub: 'Not readable' },
      }),
    );
    expect(unrelated.nodes.map((candidate) => candidate.label)).toEqual(['w1']);
    expect(unrelated.edges).toEqual([]);
  });

  it('is drawn in a flow without a group, and never takes the facts, chips or status of a resource', () => {
    const scene = sceneOf(
      neighbourhood([CENTRE, STUB], [link()]),
      options({ lens: graphLenses.dependencies, words: { ...WORDS, stub: 'Not readable' } }),
    );
    const stub = stubOf(scene);

    expect(stub).toBeDefined();
    expect(stub).not.toHaveProperty('groupId');
    expect(stub).not.toHaveProperty('chips');
    expect(stub).not.toHaveProperty('status');
  });

  it('names no resource when its node has no reference, stub or not', () => {
    const nameless: ReadNode = {
      resource: STUB.resource,
      depth: STUB.depth,
      state: STUB.state,
      unresolved: STUB.unresolved,
    };
    expect(sceneOf(neighbourhood([CENTRE, nameless]), SHOWN()).read).toEqual({
      resources: 1,
      relationships: 0,
    });
    expect(sceneOf(neighbourhood([CENTRE, nameless]), SHOWN()).nodes).toHaveLength(1);
  });
});

describe('the strength of a link', () => {
  const via = (strength: string): ReadEdge => ({
    ...edge(0, 1, 'uses'),
    origin: 'keys',
    via: { kind: 'account', value: '', rule: 'shared', strength },
  });

  it.each(['weak', 'strong'] as const)(
    'is on the line of a %s link whether or not a lens is chosen',
    (strength) => {
      const read = neighbourhood([CENTRE, GADGET], [via(strength)]);

      expect(sceneOf(read, options()).edges.map((line) => line.strength)).toEqual([strength]);
      expect(
        sceneOf(read, options({ lens: graphLenses.dependencies })).edges.map(
          (line) => line.strength,
        ),
      ).toEqual([strength]);
    },
  );

  it('is on no line that no key made', () => {
    expect(sceneOf(READ, options()).edges.every((line) => !('strength' in line))).toBe(true);
  });
});

describe('the filters', () => {
  it('leave out a kind that is turned off, with its relationships, and what only it joined to the centre', () => {
    const scene = sceneOf(READ, options({ hiddenKinds: new Set(['sprockets']) }));
    expect(scene.nodes.map((candidate) => candidate.label).sort()).toEqual(['g1', 'line-1', 'w1']);
    expect(scene.edges).toHaveLength(2);
    // What was read, and what each kind holds, is still what it was.
    expect(scene.read.resources).toBe(7);
    expect(scene.kindFacets.find((facet) => facet.id === 'sprockets')).toMatchObject({
      count: 4,
      checked: false,
    });
  });

  it('leave out a relationship that is turned off, and the resources that were drawn only by following it', () => {
    const scene = sceneOf(READ, options({ hiddenRelationships: new Set(['owns']) }));
    expect(scene.nodes.map((candidate) => candidate.label).sort()).toEqual(['g1', 'w1']);
    expect(scene.relationshipFacets.find((facet) => facet.id === 'owns')).toMatchObject({
      count: 5,
      checked: false,
    });
  });

  it('leave out the resources that are gone when asked to, and keep the centre whatever kind or state it is', () => {
    const scene = sceneOf(READ, options({ showRemoved: false }));
    expect(scene.nodes.map((candidate) => candidate.label)).not.toContain('s-gone');
    expect(scene.nodes.map((candidate) => candidate.label)).not.toContain('s-replaced');
    const centreOnly = sceneOf(
      READ,
      options({ hiddenKinds: new Set(['widgets', 'sprockets', 'assemblies', 'gadgets']) }),
    );
    expect(centreOnly.nodes.map((candidate) => candidate.label)).toEqual(['w1']);
    const removedCentre = sceneOf(
      neighbourhood([node('widgets', 'w1', 0, 'removed')]),
      options({ showRemoved: false }),
    );
    expect(removedCentre.nodes).toHaveLength(1);
  });

  it('count what the canvas draws apart from what was read', () => {
    const scene = sceneOf(READ, options({ hiddenKinds: new Set(['gadgets']) }));
    expect(scene.shown).toEqual({ resources: 6, relationships: 5 });
    expect(scene.read).toEqual({ resources: 7, relationships: 6 });
  });
});

describe('a lens over a neighbourhood', () => {
  const source = CENTRE.resource.addressKey;
  const target = OWNER.resource.addressKey;
  const placement: ReadEdge = { ...edge(0, 1, 'runs_on'), sense: 'inverse', origin: 'stored' };
  const id = idOfEdge(placement, source, target);
  const read = neighbourhood([CENTRE, OWNER], [placement]);
  const marks = {
    nodes: new Map([[target, 'added' as const]]),
    edges: new Map([[id, 'changed' as const]]),
  };

  it('reverses only the drawing, once, keeping the signed step, comparison marks and original inspector records', () => {
    const rings = sceneOf(read, options({ marks }));
    const flow = sceneOf(read, options({ marks, lens: graphLenses.placement }));

    expect(rings.nodes.find((item) => item.id === target)?.step).toBe(1);
    expect(rings.edges).toEqual([
      { id, from: source, to: target, label: 'runs on', state: 'present', mark: 'changed' },
    ]);
    expect(flow.nodes.find((item) => item.id === target)).toMatchObject({
      step: -1,
      mark: 'added',
    });
    expect(flow.edges).toEqual([
      {
        id,
        from: target,
        to: source,
        role: 'placement',
        label: 'runs on',
        state: 'present',
        mark: 'changed',
      },
    ]);
    expect(flow.edgeById.get(id)).toEqual({ id, source, target, edge: placement });
    expect(flow.edgeById.get(id)?.edge).toBe(placement);
    expect(flow.byId.get(target)?.resource).toBe(OWNER.resource);
  });

  it('limits lines, not reach, by lens; user filters still remove dangling ends and their frames', () => {
    const data = neighbourhood(
      [CENTRE, OWNER, LIVE, GONE, FAR],
      [edge(1, 0), edge(2, 1, 'runs_on'), edge(0, 3), edge(4, 3, 'runs_on')],
    );
    const lens: GraphLens = {
      ...graphLenses.placement,
      groupBy: [{ by: 'relation', type: 'runs_on' }],
      relations: ['runs_on'],
    };
    const rings = sceneOf(data, options({ showRemoved: false }));
    const flow = sceneOf(data, options({ showRemoved: false, lens }));

    expect(flow.centreId).toBe(source);
    expect(flow.read).toEqual({ resources: 5, relationships: 4 });
    expect(flow.shown).toEqual({ resources: 3, relationships: 1 });
    expect(flow.kindFacets).toEqual(rings.kindFacets);
    expect(flow.relationshipFacets).toEqual(rings.relationshipFacets);
    expect(flow.nodes.map((item) => item.id)).toEqual(
      [source, target, LIVE.resource.addressKey].sort(),
    );
    expect(flow.edges[0]).toMatchObject({ from: target, to: LIVE.resource.addressKey });
    expect(flow.groups.map((group) => group.id)).toContain(
      flow.nodes.find((item) => item.id === LIVE.resource.addressKey)?.groupId,
    );

    const hidden = sceneOf(data, options({ lens, hiddenRelationships: new Set(['owns']) }));
    expect(hidden.nodes.map((item) => item.id)).toEqual([source]);
    expect(hidden.edges).toEqual([]);
    expect(hidden.groups).toEqual([]);
    expect(hidden.edgeById.size).toBe(4);
    expect(hidden.relationshipFacets.find((facet) => facet.id === 'owns')).toMatchObject({
      checked: false,
      count: 2,
    });
  });

  it('keeps a ghost’s signed position without resurrecting its mark or a frame the read lost', () => {
    const lens: GraphLens = { ...graphLenses.ownership, groupBy: [{ by: 'kind' }] };
    const before = sceneOf(read, options({ lens, marks }));
    const ghost = ghostOf(before, target);
    expect(before.groups.map((group) => group.id)).toContain(ghost?.canvas.groupId);
    const after = sceneOf(neighbourhood([CENTRE]), options({ lens }));
    const held = ghost === undefined ? undefined : withGhost(after, ghost, WORDS);
    const gone = held?.nodes.find((item) => item.id === target);
    expect(gone).toMatchObject({ step: -1, state: 'removed', live: false });
    expect(gone?.mark).toBeUndefined();
    expect(gone?.groupId).toBeUndefined();
    expect(held?.byId.get(target)).toMatchObject({ state: 'removed', depth: -1 });
    expect(held?.shown).toEqual({ resources: 1, relationships: 0 });
  });
});

describe('a read with nothing in it', () => {
  it('is no centre and nothing drawn, and counts nothing', () => {
    const scene = sceneOf(neighbourhood([]), options());
    expect(scene).toMatchObject({
      centreId: '',
      nodes: [],
      edges: [],
      read: { resources: 0, relationships: 0 },
      steps: 1,
    });
  });

  it('holds the nodes by the id the canvas uses, for the inspector, with those the filters left out', () => {
    const scene = sceneOf(READ, options({ hiddenKinds: new Set(['sprockets']) }));
    expect(scene.byId.size).toBe(7);
    expect(scene.edgeById.size).toBe(6);
  });
});

describe('a relationship the host reads in both directions', () => {
  it('is drawn once, and an edge between resources the read does not hold is dropped', () => {
    const scene = sceneOf(
      neighbourhood([CENTRE, LIVE], [edge(0, 1), edge(0, 1), edge(0, 9)]),
      options(),
    );
    expect(scene.edges).toHaveLength(1);
    expect(scene.read.relationships).toBe(1);
  });
});

// The scene of a read that the host drew before this module moved out of the page (the files in `testdata/`: the read, and every scene below as that code made it). A change that makes any of them differ is a change of what the canvas draws.
describe('the scene of a fixed neighbourhood', () => {
  const fixture = JSON.parse(
    readFileSync(resolve(__dirname, 'testdata/neighbourhood.json'), 'utf8'),
  ) as ReadNeighbourhood;
  const golden = JSON.parse(
    readFileSync(resolve(__dirname, 'testdata/scene.golden.json'), 'utf8'),
  ) as Record<string, unknown>;

  const whole = (scene: Scene): unknown =>
    JSON.parse(
      JSON.stringify({
        nodes: scene.nodes,
        edges: scene.edges,
        kinds: scene.kinds,
        groups: scene.groups,
        boundaries: scene.boundaries,
        lanes: scene.lanes,
        direction: scene.direction,
        spine: scene.spine,
        centreId: scene.centreId,
        steps: scene.steps,
        kindFacets: scene.kindFacets,
        relationshipFacets: scene.relationshipFacets,
        read: scene.read,
        shown: scene.shown,
        byId: [...scene.byId].map(([id, held]) => [
          id,
          {
            depth: held.depth,
            state: held.state,
            unobserved: held.unobserved,
            unresolved: held.unresolved,
            addressKey: held.resource.addressKey,
          },
        ]),
        edgeById: [...scene.edgeById].map(([id, line]) => [
          id,
          {
            source: line.source,
            target: line.target,
            type: line.edge.type,
            from: line.edge.from,
            to: line.edge.to,
            sense: line.edge.sense,
            origin: line.edge.origin,
            via: line.edge.via,
          },
        ]),
        centreUnobserved: scene.centreUnobserved,
      }),
    );

  const brief = (scene: Scene): unknown =>
    JSON.parse(
      JSON.stringify({
        nodes: scene.nodes.map((drawn) => [
          drawn.label,
          drawn.step,
          drawn.state,
          drawn.stateLabel ?? null,
          drawn.live,
          drawn.mark ?? null,
        ]),
        edges: scene.edges.map((line) => [
          line.from,
          line.to,
          line.label ?? null,
          line.state,
          line.mark ?? null,
        ]),
        kinds: Object.keys(scene.kinds),
        centreId: scene.centreId,
        steps: scene.steps,
        read: scene.read,
        shown: scene.shown,
        kindFacets: scene.kindFacets.map((facet) => [
          facet.id,
          facet.label,
          facet.count,
          facet.checked,
          facet.hue,
        ]),
        relationshipFacets: scene.relationshipFacets.map((facet) => [
          facet.id,
          facet.label,
          facet.count,
          facet.checked,
        ]),
        held: [...scene.byId.keys()].length,
        centreUnobserved: scene.centreUnobserved,
      }),
    );

  const all = sceneOf(fixture, options());
  const idOf = (label: string): string =>
    all.nodes.find((candidate) => candidate.label === label)?.id ?? '';
  const without = (index: number): ReadNeighbourhood => ({
    ...fixture,
    nodes: fixture.nodes.filter((_, at) => at !== index),
    edges: fixture.edges
      .filter(
        (line) =>
          line.source !== index && line.target !== index && line.target < fixture.nodes.length,
      )
      .map((line) => ({
        ...line,
        source: line.source > index ? line.source - 1 : line.source,
        target: line.target > index ? line.target - 1 : line.target,
      })),
  });

  it('is the scene the host drew, whole, and the same with a filter on, with marks, and with a ghost', () => {
    const owner = idOf('line-1');
    const centre = idOf('w1');
    const marks = {
      nodes: new Map([
        [centre, 'changed' as const],
        [idOf('s-live'), 'added' as const],
      ]),
      edges: new Map([
        [
          all.edges.find((line) => line.from === owner && line.to === centre)?.id ?? '',
          'removed' as const,
        ],
      ]),
    };
    const ghost = ghostOf(all, idOf('s-gone'));

    expect(whole(all)).toEqual(golden.all);
    expect(brief(sceneOf(fixture, options({ showRemoved: false })))).toEqual(golden.liveOnly);
    expect(brief(sceneOf(fixture, options({ hiddenKinds: new Set(['sprockets']) })))).toEqual(
      golden.noSprockets,
    );
    expect(brief(sceneOf(fixture, options({ hiddenRelationships: new Set(['uses']) })))).toEqual(
      golden.noUses,
    );
    expect(brief(sceneOf(fixture, options({ marks })))).toEqual(golden.marked);
    expect(
      ghost === undefined ? null : brief(withGhost(sceneOf(without(3), options()), ghost, WORDS)),
    ).toEqual(golden.ghosted);
    expect(ghost === undefined ? null : brief(withGhost(all, ghost, WORDS))).toEqual(
      golden.ghostedAlready,
    );
    expect(ghostOf(all, 'not a node') ?? null).toEqual(golden.nothingToGhost);
  });

  it('gives the hue of a type, the visual of a resource and the id of a relationship as the host did', () => {
    expect(
      Object.fromEntries(
        ['widgets', 'sprockets', 'gadgets', 'assemblies', 'zzz', ''].map((type) => [
          type,
          hueOf(type),
        ]),
      ),
    ).toEqual(golden.hues);
    expect(all.nodes[0]?.visual).toEqual(golden.visual);
    expect(idOfEdge({ type: 'owns', from: '1000' }, 'a', 'b')).toBe(golden.edgeId);
  });
});
