import { isSeverity, isStatusRole, parseInstant } from '@omniviewdev/kit';
import { sceneOf, type SceneOptions } from '@omniviewdev/runtime/api';
import { graphLenses } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { SCENE_WORDS } from '../words';
import { edge, keyOf, neighbourhood, node, version } from '../testing';
import { detailsOf, inspectEdge, inspectNode } from './inspector';

const options = {
  hiddenKinds: new Set<string>(),
  hiddenRelationships: new Set<string>(),
  showRemoved: true,
  kindName: (type: string) => type,
  words: SCENE_WORDS,
};

const OWNER = node('assemblies', 'line-1', -1);
const CENTRE = node('widgets', 'w1', 0);
const CHILD = node('sprockets', 's1', 1);
const USED = node('gadgets', 'g1', 1);
const scene = sceneOf(
  neighbourhood(
    [CENTRE, OWNER, CHILD, USED],
    [edge(1, 0, 'owns'), edge(0, 2, 'owns'), edge(0, 3, 'uses')],
  ),
  options,
);
const idOf = (candidate: typeof CENTRE): string => keyOf(candidate.resource.reference.address);

describe('the inspector of a node', () => {
  it('lists its relationships as they read from it: what owns it above, and what it owns or uses after', () => {
    const inspected = inspectNode(scene, idOf(CENTRE));
    expect(
      inspected?.relations.map((relation) => [
        relation.direction,
        relation.type,
        relation.other.name,
      ]),
    ).toEqual([
      ['up', 'owns', 'line-1'],
      ['out', 'owns', 's1'],
      ['out', 'uses', 'g1'],
    ]);
  });

  it('draws each end with the visual of its kind, and says whether it still exists', () => {
    const inspected = inspectNode(scene, idOf(CENTRE));
    expect(inspected?.relations[1]?.other).toMatchObject({
      name: 's1',
      type: 'sprockets',
      state: 'live',
      visual: { type: 'type:acme/sprockets', fallback: 'box' },
    });
  });

  it('calls each end what its plugin calls it, and the id where it says none', () => {
    const named = sceneOf(
      neighbourhood(
        [CENTRE, { ...CHILD, attributes: { displayName: 'gear' } }, USED],
        [edge(0, 1), edge(0, 2)],
      ),
      options,
    );
    const inspected = inspectNode(named, idOf(CENTRE));
    expect(inspected?.relations.map(({ other }) => other.name)).toEqual(['g1', 'gear']);
    expect(inspected?.relations[1]?.other.resource?.reference.address.id).toBe('s1');
  });

  it('is nothing for a node the scene does not hold', () => {
    expect(inspectNode(scene, 'not a node')).toBeUndefined();
  });
});

describe('the inspector of a relationship', () => {
  it('has its two ends in the sense it reads, from the source to the target', () => {
    const line = [...scene.edgeById.values()].find((candidate) => candidate.edge.type === 'uses');
    const inspected = inspectEdge(scene, line?.id ?? '');
    expect(inspected).toMatchObject({
      kind: 'edge',
      source: { name: 'w1' },
      target: { name: 'g1' },
    });
    expect(inspected?.edge.edge.from).toBe('1000');
  });

  it('is nothing for a relationship the scene does not hold', () => {
    expect(inspectEdge(scene, 'nope')).toBeUndefined();
  });
});

describe('what the history says of a node at an instant', () => {
  it('is the version’s labels, details and the time it began, and says when and why it ended when it has', () => {
    const details = detailsOf(
      '250',
      [version('300', ''), version('200', '300', { endReason: 'changed' })],
      undefined,
    );
    expect(details).toMatchObject({
      kind: 'ready',
      removed: undefined,
      scanCut: false,
      recorded: {
        began: { at: '200', after: '' },
        ended: { when: { at: '300', after: '' }, reason: 'changed' },
        labels: [{ key: 'app', value: 'checkout' }],
      },
    });
  });

  it('has the end of the newest version for a node that is gone: when it was removed', () => {
    const details = detailsOf(
      '150',
      [version('100', '200')],
      version('100', '400', { endReason: 'removed' }),
    );
    expect(details).toMatchObject({
      kind: 'ready',
      removed: { when: { at: '400', after: '' }, reason: 'removed' },
    });
  });

  it('says there is no record when no version covers the instant, which is not an empty node', () => {
    expect(detailsOf('50', [version('100', '')], undefined)).toEqual({ kind: 'absent' });
  });

  it('has the labels whose values the history does not hold by key alone, apart from the ones it does, and never as none', () => {
    const only = detailsOf(
      undefined,
      [version('100', '', { labels: {}, withheldLabels: ['app.example/api-token', 'owner'] })],
      undefined,
    );
    expect(only.kind === 'ready' ? only.recorded.labels : undefined).toEqual([]);
    expect(only.kind === 'ready' ? only.recorded.withheldLabels : undefined).toEqual([
      { key: 'app.example/api-token' },
      { key: 'owner' },
    ]);
    const both = detailsOf(
      undefined,
      [version('100', '', { labels: { app: 'checkout' }, withheldLabels: ['owner'] })],
      undefined,
    );
    expect(both.kind === 'ready' ? both.recorded.labels : undefined).toEqual([
      { key: 'app', value: 'checkout' },
    ]);
    expect(both.kind === 'ready' ? both.recorded.withheldLabels : undefined).toEqual([
      { key: 'owner' },
    ]);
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
    const details = detailsOf(
      '250',
      [
        version('300', ''),
        version('200', '300', { endReason: 'changed', fromGap: '150', toGap: '260' }),
      ],
      undefined,
    );
    expect(details).toMatchObject({
      kind: 'ready',
      recorded: {
        began: { at: '200', after: '150' },
        ended: { when: { at: '300', after: '260' }, reason: 'changed' },
      },
    });
  });

  it('has the gap the newest version of a node that is gone ended in', () => {
    const details = detailsOf(
      '150',
      [version('100', '200')],
      version('100', '400', { endReason: 'removed', toGap: '350' }),
    );
    expect(details).toMatchObject({
      kind: 'ready',
      removed: { when: { at: '400', after: '350' }, reason: 'removed' },
    });
  });

  it('says whether a read named the bound on its work', () => {
    expect(detailsOf('150', [version('100', '')], undefined)).toMatchObject({
      kind: 'ready',
      scanCut: false,
    });
    expect(detailsOf('150', [version('100', '')], undefined, true)).toMatchObject({
      kind: 'ready',
      scanCut: true,
    });
  });
});

// What a card on the canvas says of a resource is what the inspector says of it: both are the facts that `inspectNode` and `inspectEdge` make, from a scene that drew them.
describe('the facts of a node and of a relationship', () => {
  const AT = 1_800_000_000_000;
  const instant = (millis: number): string => (BigInt(millis) * 1_000n).toString();
  const flow = (overrides: Partial<SceneOptions> = {}) => ({
    ...options,
    layout: 'flow' as const,
    lens: graphLenses.ownership,
    liveStatus: true,
    isStatusRole,
    isSeverity,
    parseInstant,
    pictureAt: instant(AT),
    ...overrides,
  });
  const held = (type: string, id: string, depth: number, extra: Record<string, unknown> = {}) =>
    Object.assign({}, node(type, id, depth), extra);
  const hub = held('widgets', 'w1', 0, {
    attributes: {
      status: 'Degraded',
      statusRole: 'attention',
      statusSince: instant(AT - 90_000),
      restarts: 3,
      readyReplicas: 1,
      desiredReplicas: 2,
      createdAt: AT - 90_000,
    },
    findings: { count: 2, severity: 'warning' },
  });
  const family = neighbourhood(
    [
      hub,
      node('assemblies', 'line-1', -1),
      node('sprockets', 's1', 1),
      node('sprockets', 's2', 1),
      node('gadgets', 'g1', 1),
    ],
    [edge(1, 0, 'owns'), edge(0, 2, 'owns'), edge(0, 3, 'owns'), edge(0, 4, 'uses')],
  );
  const id = idOfEdgeNode(hub);

  function idOfEdgeNode(candidate: typeof hub): string {
    return keyOf(candidate.resource.reference.address);
  }

  it('says the status and since when it began, the findings, every chip the card holds in its order, and the relationships by type', () => {
    const facts = inspectNode(sceneOf(family, flow()), id)?.facts;
    expect(facts).toEqual({
      status: {
        label: 'Degraded',
        role: 'attention',
        since: instant(AT - 90_000),
        recorded: false,
      },
      findings: { count: 2, severity: 'warning' },
      chips: [
        { id: 'restarts', text: '3 restarts' },
        { id: 'readyReplicas', text: '1/2 ready' },
        { id: 'createdAt', text: 'Age 1 min' },
      ],
      relations: [
        { type: 'owns', direction: 'up', count: 1 },
        { type: 'owns', direction: 'out', count: 2 },
        { type: 'uses', direction: 'out', count: 1 },
      ],
    });
  });

  it('says the same of the node whichever way it is asked for: the card and the inspector make the same facts of one scene', () => {
    const scene = sceneOf(family, flow());
    expect(inspectNode(scene, id)?.facts).toEqual(inspectNode(scene, id)?.facts);
    expect(inspectNode(scene, id)?.facts.chips).toBe(
      scene.nodes.find((candidate) => candidate.id === id)?.chips,
    );
  });

  it('says what was recorded of the status, as recorded, when only the details were asked for, and nothing live', () => {
    const facts = inspectNode(
      sceneOf(family, flow({ liveStatus: false, recordedStatus: true })),
      id,
    )?.facts;
    expect(facts).toMatchObject({
      status: { label: 'Degraded', role: 'attention', since: instant(AT - 90_000), recorded: true },
      findings: undefined,
    });
    expect(
      facts?.chips.map(({ id: chip }) => chip),
      'the chips of recorded facts need no live status',
    ).toEqual(['restarts', 'readyReplicas', 'createdAt']);
  });

  it('says no status and no findings while the status is off, and no status for a node that is gone', () => {
    const off = inspectNode(sceneOf(family, flow({ liveStatus: false })), id)?.facts;
    expect(off).toMatchObject({ status: undefined, findings: undefined });
    const gone = neighbourhood(
      [
        held('widgets', 'w1', 0, {
          state: 'removed',
          attributes: { status: 'Degraded', statusRole: 'attention', restarts: 3 },
        }),
        node('sprockets', 's1', 1),
      ],
      [edge(0, 1, 'owns')],
    );
    expect(inspectNode(sceneOf(gone, flow()), id)?.facts).toMatchObject({
      status: undefined,
      findings: undefined,
    });
  });

  it('says a status word with no known role by its word, and no time that is not an instant', () => {
    const word = (statusSince: unknown, statusRole: unknown) =>
      inspectNode(
        sceneOf(
          neighbourhood([
            held('widgets', 'w1', 0, {
              attributes: { status: 'Checking', statusRole, statusSince },
            }),
          ]),
          flow(),
        ),
        id,
      )?.facts.status;
    expect(word(instant(AT), 'sparkling')).toEqual({
      label: 'Checking',
      role: undefined,
      since: instant(AT),
      recorded: false,
    });
    expect(word(AT * 1_000, 'progress')).toMatchObject({ since: instant(AT) });
    for (const bad of [
      '',
      'yesterday',
      '12.5',
      '-1',
      '01',
      0,
      -5,
      1.5,
      Number.NaN,
      null,
      true,
      {},
    ]) {
      expect(word(bad, 'progress'), JSON.stringify(bad)).toMatchObject({ since: undefined });
    }
  });

  it('says what it knows of a line: how firmly it holds, where it came from, which way it reads, and when it began and ended', () => {
    const stored = {
      ...edge(0, 2, 'owns', '1000', '2000'),
      sense: 'forward',
      origin: 'stored',
    } as const;
    const joined = {
      ...edge(0, 3, 'uses', '', ''),
      sense: 'symmetric',
      origin: 'keys',
      via: { kind: 'label', value: 'app', rule: 'selector', strength: 'weak' },
    } as const;
    const scene = sceneOf(
      neighbourhood(
        [
          hub,
          node('assemblies', 'line-1', -1),
          node('sprockets', 's1', 1),
          node('gadgets', 'g1', 1),
        ],
        [stored, joined],
      ),
      flow(),
    );
    const lines = [...scene.edgeById.values()];
    const factsOf = (type: string) =>
      inspectEdge(scene, lines.find((line) => line.edge.type === type)?.id ?? '')?.facts;
    expect(factsOf('owns')).toEqual({
      strength: 'strong',
      origin: 'stored',
      sense: 'forward',
      since: '1000',
      until: '2000',
    });
    expect(factsOf('uses')).toEqual({
      strength: 'weak',
      origin: 'keys',
      sense: 'symmetric',
      since: undefined,
      until: undefined,
    });
  });
});
