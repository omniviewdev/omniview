import { describe, expect, it } from 'vitest';
import { edge, neighbourhood, node } from '../testing';
import { hueOf, sceneOf, type SceneOptions } from './scene';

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
  [edge(1, 0, 'owns'), edge(0, 2, 'owns'), edge(0, 3, 'owns', '1000', '5000'), edge(0, 4, 'owns'), edge(0, 5, 'uses'), edge(2, 6, 'owns')],
);

const options = (overrides: Partial<SceneOptions> = {}): SceneOptions => ({ hiddenKinds: new Set(), hiddenRelationships: new Set(), showRemoved: true, kindName: (type) => type.toUpperCase(), ...overrides });

describe('a neighbourhood as a scene', () => {
  const scene = sceneOf(READ, options());

  it('centres on the first node and puts every other on the ring of its distance, up or down', () => {
    expect(scene.centreId).toBe(scene.nodes.find((candidate) => candidate.label === 'w1')?.id);
    const rings = Object.fromEntries(scene.nodes.map((candidate) => [candidate.label, candidate.step]));
    expect(rings).toEqual({ w1: 0, 'line-1': 1, 's-live': 1, 's-gone': 1, 's-replaced': 1, g1: 1, 's-far': 2 });
    expect(scene.steps).toBe(2);
  });

  it('draws each relationship from its source to its target, with the word it has in that sense', () => {
    const ids = new Map(scene.nodes.map((candidate) => [candidate.id, candidate.label]));
    const lines = scene.edges.map((line) => `${ids.get(line.from) ?? '?'} ${line.label ?? ''} ${ids.get(line.to) ?? '?'}`).sort();
    expect(lines).toEqual(['line-1 owns w1', 's-live owns s-far', 'w1 owns s-gone', 'w1 owns s-live', 'w1 owns s-replaced', 'w1 uses g1']);
  });

  it('says where a resource is in its sublabel, and how a resource that is gone stands in its state and its name, never in a second line of words', () => {
    const by = Object.fromEntries(scene.nodes.map((candidate) => [candidate.label, candidate]));
    expect(by.w1).toMatchObject({ state: 'present', sublabel: 'checkout', stateLabel: undefined, live: true });
    expect(by['s-gone']).toMatchObject({ state: 'removed', stateLabel: 'No longer exists', live: false });
    expect(by['s-replaced']).toMatchObject({ state: 'removed', live: false });
    expect(by['s-replaced']?.stateLabel).toContain('another object');
    expect(by.g1?.sublabel).toBeUndefined();
    for (const candidate of scene.nodes) {
      expect(candidate.sublabel === undefined || /^[a-z0-9=,-]+$/i.test(candidate.sublabel), `${candidate.label}: ${candidate.sublabel ?? ''}`).toBe(true);
    }
  });

  it('draws a relationship that has ended as removed, and one that is current as present', () => {
    const ended = scene.edges.find((line) => line.state === 'removed');
    expect(ended).toBeDefined();
    expect(scene.edges.filter((line) => line.state === 'present')).toHaveLength(5);
  });

  it('asks for the visual of each kind through the host’s key for its type, and draws the kit’s box until the store has one', () => {
    expect(scene.nodes[0]?.visual).toMatchObject({ type: `type:acme/${scene.nodes[0]?.kind ?? ''}`, fallback: 'box' });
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
    expect(scene.kindFacets.map((facet) => [facet.id, facet.count])).toEqual([['assemblies', 1], ['gadgets', 1], ['sprockets', 4], ['widgets', 1]]);
    expect(scene.relationshipFacets.map((facet) => [facet.id, facet.label, facet.count])).toEqual([['owns', 'owns', 5], ['uses', 'uses', 1]]);
  });
});

describe('a resource that was not observed', () => {
  it('is drawn as last seen, with its connections, whatever else is true of it', () => {
    const read = neighbourhood([CENTRE, LIVE, GONE], [edge(0, 1), edge(0, 2)], { partial: true, unobservedTotal: 1, unobserved: [{ environment: 'env', type: 'sprockets', scope: 'region=checkout' }] });
    const scene = sceneOf(read, options());
    const by = Object.fromEntries(scene.nodes.map((candidate) => [candidate.label, candidate]));
    expect(by.w1?.state).toBe('present');
    expect(by['s-live']?.state).toBe('last-seen');
    expect(by['s-gone']?.state).toBe('last-seen');
    expect(by['s-gone']?.stateLabel).toContain('It has been removed since');
    expect(scene.edges.every((line) => line.state === 'last-seen')).toBe(true);
    expect(scene.centreUnobserved).toBe(false);
  });

  it('says when the centre itself is the one that was not observed', () => {
    const scene = sceneOf(neighbourhood([CENTRE], [], { partial: true, unobservedTotal: 1, unobserved: [{ environment: 'env', type: 'widgets', scope: '' }] }), options());
    expect(scene.centreUnobserved).toBe(true);
  });
});

describe('a resource that only a relationship names', () => {
  const REFERRED = node('sprockets', 's-named', 1, 'removed', [['region', 'checkout']], true);
  const scene = sceneOf(neighbourhood([CENTRE, REFERRED, LIVE], [edge(0, 1), edge(0, 2)]), options());
  const by = Object.fromEntries(scene.nodes.map((candidate) => [candidate.label, candidate]));

  it('is drawn as a resource that is referred to and not recorded, in the words of that and never as one that existed or was removed', () => {
    expect(by['s-named']?.state).toBe('unknown');
    expect(by['s-named']?.stateLabel).toBe('Referred to by a relationship, and not recorded at this time. Nothing of that name exists now');
    expect(by['s-live']?.state).toBe('present');
  });

  it('says how its name stands now, which is all there is to say of it', () => {
    const there = sceneOf(neighbourhood([CENTRE, node('sprockets', 's-named', 1, 'live', [], true)], [edge(0, 1)]), options());
    expect(there.nodes.find((candidate) => candidate.label === 's-named')?.stateLabel).toBe('Referred to by a relationship, and not recorded at this time. Something of that name exists now');
    expect(there.nodes.find((candidate) => candidate.label === 's-named')).toMatchObject({ state: 'unknown', live: true });
  });

  it('is kept for the inspector as unresolved, so that nothing is read of it', () => {
    expect(scene.byId.get(by['s-named']?.id ?? '')).toMatchObject({ unresolved: true, state: 'removed' });
    expect(scene.byId.get(by['s-live']?.id ?? '')).toMatchObject({ unresolved: false });
  });

  it('is not drawn as last seen when its population was not observed either: no state was ever read of it', () => {
    const read = neighbourhood([CENTRE, REFERRED], [edge(0, 1)], { partial: true, unobservedTotal: 1, unobserved: [{ environment: 'env', type: 'sprockets', scope: 'region=checkout' }] });
    expect(sceneOf(read, options()).nodes.find((candidate) => candidate.label === 's-named')?.state).toBe('unknown');
  });
});

describe('the filters', () => {
  it('leave out a kind that is turned off, with its relationships, and what only it joined to the centre', () => {
    const scene = sceneOf(READ, options({ hiddenKinds: new Set(['sprockets']) }));
    expect(scene.nodes.map((candidate) => candidate.label).sort()).toEqual(['g1', 'line-1', 'w1']);
    expect(scene.edges).toHaveLength(2);
    // What was read, and what each kind holds, is still what it was.
    expect(scene.read.resources).toBe(7);
    expect(scene.kindFacets.find((facet) => facet.id === 'sprockets')).toMatchObject({ count: 4, checked: false });
  });

  it('leave out a relationship that is turned off, and the resources that were drawn only by following it', () => {
    const scene = sceneOf(READ, options({ hiddenRelationships: new Set(['owns']) }));
    expect(scene.nodes.map((candidate) => candidate.label).sort()).toEqual(['g1', 'w1']);
    expect(scene.relationshipFacets.find((facet) => facet.id === 'owns')).toMatchObject({ count: 5, checked: false });
  });

  it('leave out the resources that are gone when asked to, and keep the centre whatever kind or state it is', () => {
    const scene = sceneOf(READ, options({ showRemoved: false }));
    expect(scene.nodes.map((candidate) => candidate.label)).not.toContain('s-gone');
    expect(scene.nodes.map((candidate) => candidate.label)).not.toContain('s-replaced');
    const centreOnly = sceneOf(READ, options({ hiddenKinds: new Set(['widgets', 'sprockets', 'assemblies', 'gadgets']) }));
    expect(centreOnly.nodes.map((candidate) => candidate.label)).toEqual(['w1']);
    const removedCentre = sceneOf(neighbourhood([node('widgets', 'w1', 0, 'removed')]), options({ showRemoved: false }));
    expect(removedCentre.nodes).toHaveLength(1);
  });

  it('count what the canvas draws apart from what was read', () => {
    const scene = sceneOf(READ, options({ hiddenKinds: new Set(['gadgets']) }));
    expect(scene.shown).toEqual({ resources: 6, relationships: 5 });
    expect(scene.read).toEqual({ resources: 7, relationships: 6 });
  });
});

describe('a read with nothing in it', () => {
  it('is no centre and nothing drawn, and counts nothing', () => {
    const scene = sceneOf(neighbourhood([]), options());
    expect(scene).toMatchObject({ centreId: '', nodes: [], edges: [], read: { resources: 0, relationships: 0 }, steps: 1 });
  });

  it('holds the nodes by the id the canvas uses, for the inspector, with those the filters left out', () => {
    const scene = sceneOf(READ, options({ hiddenKinds: new Set(['sprockets']) }));
    expect(scene.byId.size).toBe(7);
    expect(scene.edgeById.size).toBe(6);
  });
});

describe('a relationship the host reads in both directions', () => {
  it('is drawn once, and an edge between resources the read does not hold is dropped', () => {
    const scene = sceneOf(neighbourhood([CENTRE, LIVE], [edge(0, 1), edge(0, 1), edge(0, 9)]), options());
    expect(scene.edges).toHaveLength(1);
    expect(scene.read.relationships).toBe(1);
  });
});
