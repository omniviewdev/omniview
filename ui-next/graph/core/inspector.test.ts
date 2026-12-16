import { sceneOf } from '@omniviewdev/runtime/api';
import { resourceKeyOf } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { SCENE_WORDS } from '../words';
import { edge, neighbourhood, node, version } from '../testing';
import { detailsOf, inspectEdge, inspectNode } from './inspector';

const options = { hiddenKinds: new Set<string>(), hiddenRelationships: new Set<string>(), showRemoved: true, kindName: (type: string) => type, words: SCENE_WORDS };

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
