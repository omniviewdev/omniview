import { describe, expect, it } from 'vitest';
import { edge, neighbourhood, node, version } from '../testing';
import { attributeFacts, detailsOf, inspectEdge, inspectNode, labelsOf, MOST_DETAILS, MOST_ITEMS, versionAt } from './inspector';
import { resourceKeyOf } from '@omniviewdev/runtime/ui/v2';
import { sceneOf } from './scene';

const options = { hiddenKinds: new Set<string>(), hiddenRelationships: new Set<string>(), showRemoved: true, kindName: (type: string) => type };

const OWNER = node('assemblies', 'line-1', -1);
const CENTRE = node('widgets', 'w1', 0);
const CHILD = node('sprockets', 's1', 1);
const USED = node('gadgets', 'g1', 1);
const scene = sceneOf(neighbourhood([CENTRE, OWNER, CHILD, USED], [edge(1, 0, 'owns'), edge(0, 2, 'owns'), edge(0, 3, 'uses')]), options);
const idOf = (candidate: typeof CENTRE): string => resourceKeyOf(candidate.resource.reference.address);

describe('the inspector of a node', () => {
  it('lists its relationships as they read from it: what owns it above, and what it owns or uses after', () => {
    const inspected = inspectNode(scene, idOf(CENTRE));
    expect(inspected?.relations.map((relation) => [relation.direction, relation.type, relation.other.name])).toEqual([
      ['up', 'owns', 'line-1'],
      ['out', 'owns', 's1'],
      ['out', 'uses', 'g1'],
    ]);
  });

  it('draws each end with the visual of its kind, and says whether it still exists', () => {
    const inspected = inspectNode(scene, idOf(CENTRE));
    expect(inspected?.relations[1]?.other).toMatchObject({ name: 's1', type: 'sprockets', state: 'live', visual: { type: 'type:acme/sprockets', fallback: 'box' } });
  });

  it('is nothing for a node the scene does not hold', () => {
    expect(inspectNode(scene, 'not a node')).toBeUndefined();
  });
});

describe('the inspector of a relationship', () => {
  it('has its two ends in the sense it reads, from the source to the target', () => {
    const line = [...scene.edgeById.values()].find((candidate) => candidate.edge.type === 'uses');
    const inspected = inspectEdge(scene, line?.id ?? '');
    expect(inspected).toMatchObject({ kind: 'edge', source: { name: 'w1' }, target: { name: 'g1' } });
    expect(inspected?.edge.edge.from).toBe('1000');
  });

  it('is nothing for a relationship the scene does not hold', () => {
    expect(inspectEdge(scene, 'nope')).toBeUndefined();
  });
});

describe('the version of a resource at an instant', () => {
  const list = [version('300', ''), version('200', '300'), version('100', '200')];

  it('is the current one for now, and the one whose interval holds the instant for a time', () => {
    expect(versionAt(list, undefined)?.from).toBe('300');
    expect(versionAt(list, '250')?.from).toBe('200');
    expect(versionAt(list, '200')?.from).toBe('200');
    expect(versionAt(list, '300')?.from).toBe('300');
    expect(versionAt(list, '999')?.from).toBe('300');
  });

  it('is none for a time before the first, and none for now when the newest has ended', () => {
    expect(versionAt(list, '50')).toBeUndefined();
    expect(versionAt([version('100', '200')], undefined)).toBeUndefined();
  });
});

describe('what was recorded of a version', () => {
  it('has its labels in order of key, a label with no value being the key alone', () => {
    expect(labelsOf({ tier: 'backend', app: 'checkout' })).toEqual([{ key: 'app', value: 'checkout' }, { key: 'tier', value: 'backend' }]);
  });

  it('has a line for each key of its details, nested ones as text, and nothing recorded as a value of nothing', () => {
    expect(attributeFacts({ phase: 'Running', restarts: 1, ready: false, owner: null, ports: [80, 443] })).toEqual({
      facts: [
        { id: 'phase', label: 'phase', value: 'Running', mono: true },
        { id: 'restarts', label: 'restarts', value: '1', mono: false },
        { id: 'ready', label: 'ready', value: 'false', mono: false },
        { id: 'owner', label: 'owner', value: undefined, mono: false },
        { id: 'ports', label: 'ports', value: '80, 443', mono: true, items: ['80', '443'], moreItems: 0 },
      ],
      more: 0,
    });
  });

  it('is nothing when the version has no object of details: none were recorded, which is not an empty list', () => {
    for (const attributes of [null, undefined, 'text', 5, [1, 2]]) {
      expect(attributeFacts(attributes)).toBeUndefined();
    }
  });

  it('lists a bounded number of details and says how many it left out', () => {
    const many = Object.fromEntries(Array.from({ length: MOST_DETAILS + 7 }, (_, index) => [`k${String(index)}`, index]));
    const facts = attributeFacts(many);
    expect(facts?.facts).toHaveLength(MOST_DETAILS);
    expect(facts?.more).toBe(7);
  });

  it('cuts a very long value', () => {
    const value = attributeFacts({ blob: 'x'.repeat(1000) })?.facts[0]?.value;
    expect(value).toHaveLength(240);
    expect(value?.endsWith('…')).toBe(true);
  });
});

describe('what the history says of a node at an instant', () => {
  it('is the version’s labels, details and the time it began, and says when and why it ended when it has', () => {
    const details = detailsOf('250', [version('300', ''), version('200', '300', { endReason: 'changed' })], undefined);
    expect(details).toMatchObject({ kind: 'ready', removed: undefined, scanCut: false, recorded: { began: { at: '200', after: '' }, ended: { when: { at: '300', after: '' }, reason: 'changed' }, labels: [{ key: 'app', value: 'checkout' }] } });
  });

  it('has the end of the newest version for a node that is gone: when it was removed', () => {
    const details = detailsOf('150', [version('100', '200')], version('100', '400', { endReason: 'removed' }));
    expect(details).toMatchObject({ kind: 'ready', removed: { when: { at: '400', after: '' }, reason: 'removed' } });
  });

  it('says there is no record when no version covers the instant, which is not an empty node', () => {
    expect(detailsOf('50', [version('100', '')], undefined)).toEqual({ kind: 'absent' });
  });

  it('has the labels whose values the history does not hold by key alone, apart from the ones it does, and never as none', () => {
    const only = detailsOf(undefined, [version('100', '', { labels: {}, withheldLabels: ['app.example/api-token', 'owner'] })], undefined);
    expect(only.kind === 'ready' ? only.recorded.labels : undefined).toEqual([]);
    expect(only.kind === 'ready' ? only.recorded.withheldLabels : undefined).toEqual([{ key: 'app.example/api-token' }, { key: 'owner' }]);
    const both = detailsOf(undefined, [version('100', '', { labels: { app: 'checkout' }, withheldLabels: ['owner'] })], undefined);
    expect(both.kind === 'ready' ? both.recorded.labels : undefined).toEqual([{ key: 'app', value: 'checkout' }]);
    expect(both.kind === 'ready' ? both.recorded.withheldLabels : undefined).toEqual([{ key: 'owner' }]);
  });

  it('keeps a version with no details apart from one with an empty list of them', () => {
    const none = detailsOf(undefined, [version('100', '', { attributes: null })], undefined);
    expect(none).toMatchObject({ kind: 'ready', recorded: { attributes: undefined } });
    const empty = detailsOf(undefined, [version('100', '', { attributes: {} })], undefined);
    expect(empty).toMatchObject({ kind: 'ready', recorded: { attributes: [] } });
  });
});

describe('the details that are lists', () => {
  it('have their items, and keep an object, a list with an object in it and an empty list as text', () => {
    const facts = attributeFacts({ images: ['docker.io/library/busybox', 'sidecar:1'], limits: { cpu: '1' }, mixed: [1, { a: 2 }], none: [] })?.facts;
    expect(facts?.[0]).toEqual({ id: 'images', label: 'images', value: 'docker.io/library/busybox, sidecar:1', mono: true, items: ['docker.io/library/busybox', 'sidecar:1'], moreItems: 0 });
    expect(facts?.slice(1)).toEqual([
      { id: 'limits', label: 'limits', value: '{"cpu":"1"}', mono: false },
      { id: 'mixed', label: 'mixed', value: '[1,{"a":2}]', mono: false },
      { id: 'none', label: 'none', value: '[]', mono: false },
    ]);
  });

  it('list a dozen items at most of a long list, and say how many were left out', () => {
    const facts = attributeFacts({ ports: Array.from({ length: MOST_ITEMS + 5 }, (_, index) => index) })?.facts;
    expect(facts?.[0]?.items).toHaveLength(MOST_ITEMS);
    expect(facts?.[0]?.moreItems).toBe(5);
  });
});

describe('the gaps in what the history observed, in what it says of a node', () => {
  it('has the start of the gap a version began or ended in, for one the host noticed only after a gap', () => {
    const details = detailsOf('250', [version('300', ''), version('200', '300', { endReason: 'changed', fromGap: '150', toGap: '260' })], undefined);
    expect(details).toMatchObject({ kind: 'ready', recorded: { began: { at: '200', after: '150' }, ended: { when: { at: '300', after: '260' }, reason: 'changed' } } });
  });

  it('has the gap the newest version of a node that is gone ended in', () => {
    const details = detailsOf('150', [version('100', '200')], version('100', '400', { endReason: 'removed', toGap: '350' }));
    expect(details).toMatchObject({ kind: 'ready', removed: { when: { at: '400', after: '350' }, reason: 'removed' } });
  });

  it('says whether a read named the bound on its work', () => {
    expect(detailsOf('150', [version('100', '')], undefined)).toMatchObject({ kind: 'ready', scanCut: false });
    expect(detailsOf('150', [version('100', '')], undefined, true)).toMatchObject({ kind: 'ready', scanCut: true });
  });
});
