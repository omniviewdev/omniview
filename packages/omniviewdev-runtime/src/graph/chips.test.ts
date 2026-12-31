import { formatUnit, isSeverity, parseInstant, type GraphChip } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import type { GraphChipHint, GraphHints } from '../visuals/types';
import { graphAgesMatter, graphChips } from './graphChips';
import { graphHintAttributes, nodeHint } from './hints';
import { graphVisuals } from './hints.fixtures';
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
  sceneOf,
  withGhost,
  type Scene,
  type SceneOptions,
  type SceneWords,
} from './scene';

// The chips the host says by itself (restarts, ready, age), the badge of open findings, and what the inspector holds of both.

const chipWords = {
  restarts: (count: number) => `${String(count)} restarts`,
  ready: (count: number, desired?: number) =>
    desired === undefined ? `${String(count)} ready` : `${String(count)}/${String(desired)} ready`,
  age: (seconds: number) => `age ${String(seconds)} s`,
};
const WORDS: SceneWords = {
  relationship: (type) => type,
  stateLabel: (state) => state,
  chips: chipWords,
};

// A fixed picture instant, in milliseconds, and the same instant as the kit reads it: microseconds.
const AT = 1_800_000_000_000;
const instant = (millis: number): string => (BigInt(millis) * 1_000n).toString();
const picture = BigInt(AT) * 1_000n;

describe('the chips the host says of a node', () => {
  const plugin: readonly GraphChip[] = [{ id: 'role', text: 'primary' }];

  it('says none without words and hands the plugin chips back as they are', () => {
    expect(graphChips({ restarts: 3 }, plugin, undefined, picture)).toBe(plugin);
    expect(graphChips({ restarts: 3 }, undefined, undefined, picture)).toBeUndefined();
  });

  it('hands the plugin chips back as they are when the node holds none of the facts it knows', () => {
    expect(graphChips({ role: 'primary' }, plugin, chipWords, picture)).toBe(plugin);
    expect(graphChips(undefined, undefined, chipWords, picture)).toBeUndefined();
    expect(graphChips({}, undefined, chipWords, picture)).toBeUndefined();
  });

  it('says a recorded zero and says nothing for a fact that is missing', () => {
    expect(graphChips({ restarts: 0 }, undefined, chipWords, undefined)).toEqual([
      { id: 'restarts', text: '0 restarts' },
    ]);
    expect(
      graphChips({ readyReplicas: 0, desiredReplicas: 0 }, undefined, chipWords, undefined),
    ).toEqual([{ id: 'readyReplicas', text: '0/0 ready' }]);
    // How many are wanted does not say how many are ready.
    expect(graphChips({ desiredReplicas: 3 }, undefined, chipWords, undefined)).toBeUndefined();
  });

  it.each([
    ['negative', -1],
    ['fractional', 1.5],
    ['not a number', Number.NaN],
    ['infinite', Number.POSITIVE_INFINITY],
    ['beyond the safe integers', 2 ** 53],
    ['text', '3'],
    ['boolean', true],
    ['null', null],
    ['a list', [3]],
    ['an object', { count: 3 }],
    ['a big integer', BigInt(3)],
  ])('says nothing of a count that is %s', (_, value) => {
    expect(
      graphChips(
        { restarts: value, readyReplicas: value, desiredReplicas: value },
        undefined,
        chipWords,
        picture,
      ),
    ).toBeUndefined();
  });

  it('says how many are ready of how many are wanted only when both are counts', () => {
    expect(
      graphChips({ readyReplicas: 2, desiredReplicas: 3 }, undefined, chipWords, undefined),
    ).toEqual([{ id: 'readyReplicas', text: '2/3 ready' }]);
    expect(graphChips({ readyReplicas: 2 }, undefined, chipWords, undefined)).toEqual([
      { id: 'readyReplicas', text: '2 ready' },
    ]);
    expect(
      graphChips({ readyReplicas: 2, desiredReplicas: -3 }, undefined, chipWords, undefined),
    ).toEqual([{ id: 'readyReplicas', text: '2 ready' }]);
    expect(
      graphChips({ readyReplicas: '2', desiredReplicas: 3 }, undefined, chipWords, undefined),
    ).toBeUndefined();
  });

  it('says an age in whole seconds, only for a recent creation at the certified instant', () => {
    const at = (created: unknown) =>
      graphChips({ createdAt: created }, undefined, chipWords, picture);
    expect(at(AT)).toEqual([{ id: 'createdAt', text: 'age 0 s' }]);
    expect(at(AT - 1_999)).toEqual([{ id: 'createdAt', text: 'age 1 s' }]);
    expect(at(AT - 3_599_999)).toEqual([{ id: 'createdAt', text: 'age 3599 s' }]);
    // An hour is no longer recent, and a creation after the picture says nothing.
    expect(at(AT - 3_600_000)).toBeUndefined();
    expect(at(AT + 1)).toBeUndefined();
    // No certified instant: no age. There is no clock to ask instead.
    expect(graphChips({ createdAt: AT - 1_000 }, undefined, chipWords, undefined)).toBeUndefined();
    for (const created of [
      0,
      -1,
      1.5,
      Number.NaN,
      Number.POSITIVE_INFINITY,
      2 ** 60,
      String(AT - 1_000),
      null,
      true,
      BigInt(AT - 1_000),
      { valueOf: () => AT - 1_000 },
    ]) {
      expect(at(created)).toBeUndefined();
    }
  });

  it('puts the host chips first, lends them the plugin tone of the same fact and does not draw a fact twice', () => {
    const declared: readonly GraphChip[] = [
      { id: 'role', text: 'primary' },
      { id: 'restarts', text: '3', tone: 'warning' },
      { id: 'readyReplicas', text: '2' },
      { id: 'desiredReplicas', text: '3' },
      { id: 'createdAt', text: '1.5 min' },
      { id: 'zone', text: 'north' },
    ];
    expect(
      graphChips(
        { restarts: 3, readyReplicas: 2, desiredReplicas: 3, createdAt: AT - 90_000 },
        declared,
        chipWords,
        picture,
      ),
    ).toEqual([
      { id: 'restarts', text: '3 restarts', tone: 'warning' },
      { id: 'readyReplicas', text: '2/3 ready' },
      { id: 'createdAt', text: 'age 90 s' },
      { id: 'role', text: 'primary' },
      { id: 'zone', text: 'north' },
    ]);
  });

  it('keeps the plugin chip of a fact the host did not say', () => {
    const declared: readonly GraphChip[] = [
      { id: 'desiredReplicas', text: '3' },
      { id: 'createdAt', text: 'Dec 3' },
      { id: 'restarts', text: '5' },
    ];
    expect(
      graphChips(
        { desiredReplicas: 3, createdAt: AT - 7_200_000, restarts: 'many' },
        declared,
        chipWords,
        picture,
      ),
    ).toBe(declared);

    // The ready chip says the wanted count, and a wanted count that is not one is hidden with it.
    expect(
      graphChips({ readyReplicas: 1, desiredReplicas: 3 }, declared, chipWords, undefined),
    ).toEqual([
      { id: 'readyReplicas', text: '1/3 ready' },
      { id: 'createdAt', text: 'Dec 3' },
      { id: 'restarts', text: '5' },
    ]);
  });

  it('coerces no value: an object is not a count, and only own facts are read', () => {
    const trap = {
      valueOf: () => {
        throw new Error('coerced');
      },
      toString: () => {
        throw new Error('coerced');
      },
    };
    expect(
      graphChips(
        { restarts: trap, readyReplicas: trap, desiredReplicas: trap, createdAt: trap },
        undefined,
        chipWords,
        picture,
      ),
    ).toBeUndefined();
    expect(
      graphChips(
        Object.create({ restarts: 3, readyReplicas: 2, createdAt: AT }) as Record<string, unknown>,
        undefined,
        chipWords,
        picture,
      ),
    ).toBeUndefined();
  });
});

describe('when the instant of a picture matters to what its cards say', () => {
  const made = (created: unknown, state: ReadNode['state'] = 'live') =>
    [{ state, attributes: { createdAt: created } }] as const;
  const words: SceneWords['chips'] = chipWords;

  it('matters while a live resource was made less than an hour before it, and until the instant has passed the moment it was made', () => {
    expect(graphAgesMatter(made(AT), picture)).toBe(true);
    expect(graphAgesMatter(made(AT - 1_999), picture)).toBe(true);
    expect(graphAgesMatter(made(AT - 3_599_999), picture)).toBe(true);
    // Not made yet at this instant: it says nothing now, and an age at a later one.
    expect(graphAgesMatter(made(AT + 1), picture)).toBe(true);
    expect(
      graphAgesMatter([...made(AT - 7_200_000), ...made(AT - 1_000)], picture),
      'one is enough',
    ).toBe(true);
  });

  it('does not matter for a read of resources made an hour ago or more, nor for what says no creation, no instant or is not live', () => {
    expect(graphAgesMatter(made(AT - 3_600_000), picture)).toBe(false);
    expect(graphAgesMatter(made(AT - 7_200_000), picture)).toBe(false);
    expect(graphAgesMatter([], picture)).toBe(false);
    expect(
      graphAgesMatter(
        [{ state: 'live' as const }, { state: 'live' as const, attributes: { restarts: 1 } }],
        picture,
      ),
    ).toBe(false);
    expect(
      graphAgesMatter(made(AT - 1_000), undefined),
      'without an instant nothing says an age',
    ).toBe(false);
    for (const state of ['removed', 'historical', ''] as const) {
      expect(graphAgesMatter(made(AT - 1_000, state), picture), state).toBe(false);
    }

    for (const created of [
      0,
      -1,
      1.5,
      Number.NaN,
      Number.POSITIVE_INFINITY,
      2 ** 60,
      String(AT - 1_000),
      null,
      true,
      BigInt(AT - 1_000),
    ]) {
      expect(graphAgesMatter(made(created), picture), String(created)).toBe(false);
    }
  });

  it('says exactly when the chips of the card move with it: where it does not matter, they are the same at every later instant', () => {
    const created = [
      AT,
      AT - 1_000,
      AT - 3_599_999,
      AT - 3_600_000,
      AT - 86_400_000,
      AT + 5_000,
      0,
      'now',
    ];
    const later = [0, 1_000, 59_000, 3_599_999, 3_600_000, 86_400_000].map(
      (millis) => picture + BigInt(millis) * 1_000n,
    );
    for (const at of created) {
      const matters = graphAgesMatter(made(at), picture);
      if (!matters) {
        for (const instant of later) {
          expect(
            graphChips({ createdAt: at }, undefined, words, instant),
            `created ${String(at)}, drawn as of ${String(instant)}`,
          ).toBeUndefined();
        }
      }
    }

    // And where it matters, the chip does move.
    expect(graphAgesMatter(made(AT - 1_000), picture)).toBe(true);
    expect(graphChips({ createdAt: AT - 1_000 }, undefined, words, picture)).not.toEqual(
      graphChips({ createdAt: AT - 1_000 }, undefined, words, picture + 5_000_000n),
    );
  });
});

// A small neighbourhood of one plugin, as scene.test.ts draws one: the centre is a deployment.
const key = (type: string, id: string): string =>
  JSON.stringify(['omniview.address.v1', 'acme', 'north-authority', type, [], id]);

const resource = (type: string, id: string): ReadResource => ({
  pluginID: 'acme',
  route: { connection: 'north' },
  reference: { address: { provider: 'acme', authority: 'north-authority', type, scope: [], id } },
  addressKey: key(type, id),
});

type Held = {
  readonly state?: ReadNodeState;
  readonly unresolved?: boolean;
  readonly attributes?: ReadNode['attributes'];
  readonly findings?: unknown;
};

function node(
  type: string,
  id: string,
  depth: number,
  { state = 'live', unresolved = false, attributes, findings }: Held = {},
): ReadNode {
  const held: ReadNode = {
    resource: resource(type, id),
    depth,
    state,
    unresolved,
    ...(attributes === undefined ? {} : { attributes }),
  };
  return findings === undefined ? held : Object.assign({}, held, { findings });
}

const owns = (source: number, target: number): ReadEdge => ({
  source,
  target,
  type: 'owns',
  from: '1000',
  to: '',
});

const read = (
  nodes: readonly ReadNode[],
  edges: readonly ReadEdge[] = [],
  unobserved: readonly ReadPopulation[] = [],
): ReadNeighbourhood => ({
  nodes,
  edges,
  coverage: { unobserved },
  truncation: { truncated: false, causes: [] },
});

const DEPLOYMENT = { provider: 'acme', type: 'deployments' } as const;
const POD = { provider: 'acme', type: 'pods' } as const;
const visuals = graphVisuals([
  [
    DEPLOYMENT,
    {
      types: [
        { target: DEPLOYMENT, chips: [{ fact: 'readyReplicas' }, { fact: 'desiredReplicas' }] },
      ],
    },
  ],
  [
    POD,
    {
      types: [{ target: POD, chips: [{ fact: 'role' }, { fact: 'restarts', attentionAbove: 0 }] }],
    },
  ],
]);

const options = (overrides: Partial<SceneOptions> = {}): SceneOptions => ({
  hiddenKinds: new Set(),
  hiddenRelationships: new Set(),
  showRemoved: true,
  kindName: (type) => type,
  words: WORDS,
  layout: 'flow',
  formatUnit,
  ...overrides,
});
// A picture of now: what the host admits when it read the current neighbourhood, certified its instant and was asked for live status.
const now = (overrides: Partial<SceneOptions> = {}): SceneOptions =>
  options({
    graphVisuals: visuals,
    liveStatus: true,
    isSeverity,
    pictureAt: instant(AT),
    parseInstant,
    ...overrides,
  });

function canvasOf(scene: Scene, id: string) {
  const found = scene.nodes.find(({ label }) => label === id);
  if (found === undefined) {
    throw new Error(`Missing node: ${id}`);
  }

  return found;
}

const inspected = (scene: Scene, type: string, id: string) => scene.byId.get(key(type, id));
const chipsOf = (scene: Scene, id: string) =>
  canvasOf(scene, id).chips?.map(({ id: chip, text, tone }) =>
    tone === undefined ? `${chip}: ${text}` : `${chip}: ${text} (${tone})`,
  );

const WEB = node('deployments', 'web', 0, {
  attributes: { readyReplicas: 2, desiredReplicas: 3, createdAt: AT - 90_000 },
});
const BUSY = node('pods', 'web-1', 1, { attributes: { role: 'primary', restarts: 2 } });
const CALM = node('pods', 'web-2', 1, { attributes: { restarts: 0 } });
const NEW = node('pods', 'web-3', 1, { attributes: { role: 'replica' } });
const FAMILY = read([WEB, BUSY, CALM, NEW], [owns(0, 1), owns(0, 2), owns(0, 3)]);

describe('the chips of a flow card', () => {
  it('says the recorded facts before the plugin chips, and says a zero but not a missing fact', () => {
    const scene = sceneOf(FAMILY, now());
    expect(chipsOf(scene, 'web')).toEqual(['readyReplicas: 2/3 ready', 'createdAt: age 90 s']);
    expect(chipsOf(scene, 'web-1')).toEqual(['restarts: 2 restarts (warning)', 'role: primary']);
    expect(chipsOf(scene, 'web-2')).toEqual(['restarts: 0 restarts']);
    expect(chipsOf(scene, 'web-3')).toEqual(['role: replica']);
  });

  it('needs no visuals of a plugin, and then lends no tone', () => {
    const scene = sceneOf(FAMILY, options({ pictureAt: instant(AT), parseInstant }));
    expect(chipsOf(scene, 'web')).toEqual(['readyReplicas: 2/3 ready', 'createdAt: age 90 s']);
    expect(chipsOf(scene, 'web-1')).toEqual(['restarts: 2 restarts']);
    expect(chipsOf(scene, 'web-3')).toBeUndefined();
  });

  it('says the same recorded chips whether or not live status is on: they need no live signal', () => {
    const live = sceneOf(FAMILY, now());
    for (const overrides of [
      { liveStatus: false },
      { liveStatus: undefined },
      { liveStatus: false, recordedStatus: true },
    ] satisfies Partial<SceneOptions>[]) {
      const recorded = sceneOf(FAMILY, now(overrides));
      for (const id of ['web', 'web-1', 'web-2', 'web-3']) {
        expect(chipsOf(recorded, id)).toEqual(chipsOf(live, id));
      }
    }
  });

  it('is the same on a past picture, whose instant is the one that was asked for', () => {
    const past = sceneOf(
      FAMILY,
      options({ graphVisuals: visuals, pictureAt: instant(AT - 30_000), parseInstant }),
    );
    expect(chipsOf(past, 'web')).toEqual(['readyReplicas: 2/3 ready', 'createdAt: age 60 s']);
    expect(chipsOf(past, 'web-1')).toEqual(['restarts: 2 restarts (warning)', 'role: primary']);
  });

  it('shows no age without an instant that the caller certified, and none for a comparison', () => {
    const noInstant = sceneOf(FAMILY, now({ pictureAt: undefined }));
    const noReader = sceneOf(FAMILY, now({ parseInstant: undefined }));
    const notAnInstant = sceneOf(FAMILY, now({ pictureAt: 'now' }));
    const compared = sceneOf(FAMILY, now({ marks: { nodes: new Map(), edges: new Map() } }));
    for (const scene of [noInstant, noReader, notAnInstant, compared]) {
      expect(chipsOf(scene, 'web')).toEqual(['readyReplicas: 2/3 ready']);
    }
    // The recorded counts stay: they are facts of the picture, with no instant of their own.
    expect(chipsOf(compared, 'web-1')).toEqual(['restarts: 2 restarts (warning)', 'role: primary']);
  });

  it('shows no age for a creation that is not recent or is after the picture', () => {
    for (const createdAt of [AT - 3_600_000, AT + 1_000]) {
      const centre = node('deployments', 'web', 0, {
        attributes: { readyReplicas: 2, desiredReplicas: 3, createdAt },
      });
      expect(chipsOf(sceneOf(read([centre]), now()), 'web')).toEqual(['readyReplicas: 2/3 ready']);
    }
  });

  it('says the counts of a resource that is gone, but not an age', () => {
    const gone = [
      node('pods', 'web-1', 1, {
        state: 'removed',
        attributes: { role: 'primary', restarts: 2, createdAt: AT - 90_000 },
      }),
      node('pods', 'web-2', 1, {
        state: 'historical',
        attributes: { restarts: 1, createdAt: AT - 90_000 },
      }),
    ];
    const scene = sceneOf(
      read([WEB, ...gone], [owns(0, 1), owns(0, 2)]),
      options({ graphVisuals: visuals, pictureAt: instant(AT), parseInstant }),
    );
    expect(chipsOf(scene, 'web-1')).toEqual(['restarts: 2 restarts (warning)', 'role: primary']);
    expect(chipsOf(scene, 'web-2')).toEqual(['restarts: 1 restarts (warning)']);
    expect(chipsOf(scene, 'web')).toEqual(['readyReplicas: 2/3 ready', 'createdAt: age 90 s']);
  });

  it('draws the plugin chips alone without the caller’s words', () => {
    const scene = sceneOf(
      FAMILY,
      now({ words: { relationship: (type) => type, stateLabel: (state) => state } }),
    );
    expect(chipsOf(scene, 'web')).toEqual(['readyReplicas: 2', 'desiredReplicas: 3']);
    expect(chipsOf(scene, 'web-1')).toEqual(['role: primary', 'restarts: 2 (warning)']);
  });

  it('draws no chip on rings', () => {
    const scene = sceneOf(FAMILY, now({ layout: undefined }));
    expect(scene.nodes.some((drawn) => drawn.chips !== undefined)).toBe(false);
    expect([...scene.byId.values()].some((held) => held.chips !== undefined)).toBe(false);
  });

  it('keeps the plugin chips of a node that was not observed and gives it none of the host’s', () => {
    const unobserved = sceneOf(
      read(FAMILY.nodes, FAMILY.edges, [{ type: 'pods', scope: '' }]),
      now(),
    );
    expect(chipsOf(unobserved, 'web')).toEqual(['readyReplicas: 2/3 ready', 'createdAt: age 90 s']);
    expect(chipsOf(unobserved, 'web-1')).toEqual(['role: primary', 'restarts: 2 (warning)']);
    expect(chipsOf(unobserved, 'web-2')).toEqual(['restarts: 0']);
  });

  it('says no host chip anywhere when the centre was not read', () => {
    const lost = sceneOf(
      read(FAMILY.nodes, FAMILY.edges, [{ type: 'deployments', scope: '' }]),
      now(),
    );
    expect(chipsOf(lost, 'web')).toEqual(['readyReplicas: 2', 'desiredReplicas: 3']);
    expect(chipsOf(lost, 'web-1')).toEqual(['role: primary', 'restarts: 2 (warning)']);

    const stub: ReadNode = {
      resource: {
        pluginID: 'acme',
        route: { connection: 'north' },
        addressKey: key('deployments', 'hidden'),
      },
      depth: 0,
      state: 'live',
      unresolved: false,
      stub: { plugin: 'acme', type: 'deployments' },
    };
    const withheld = sceneOf(read([stub, BUSY], [owns(0, 1)]), now());
    expect(chipsOf(withheld, 'web-1')).toEqual(['role: primary', 'restarts: 2 (warning)']);
  });

  it('gives the inspector the very record it was read from, with the chips of the card', () => {
    const scene = sceneOf(FAMILY, now());
    const held = inspected(scene, 'deployments', 'web');
    expect(held?.resource).toBe(WEB.resource);
    expect(held?.attributes).toBe(WEB.attributes);
    expect(held?.chips).toBe(canvasOf(scene, 'web').chips);
    expect(held?.chips?.map(({ id }) => id)).toEqual(['readyReplicas', 'createdAt']);
    // A node that draws none holds none.
    expect(
      inspected(sceneOf(read([node('deployments', 'bare', 0)]), now()), 'deployments', 'bare'),
    ).not.toHaveProperty('chips');
  });
});

describe('the findings of a flow card', () => {
  const centre = (findings: unknown, held: Held = {}) =>
    node('deployments', 'web', 0, { ...held, findings });
  const child = (findings: unknown, held: Held = {}) =>
    node('pods', 'web-1', 1, { ...held, findings });
  const drawn = (
    nodes: readonly ReadNode[],
    overrides: Partial<SceneOptions> = {},
    unobserved: readonly ReadPopulation[] = [],
  ) =>
    sceneOf(
      read(
        nodes,
        nodes.slice(1).map((_, index) => owns(0, index + 1)),
        unobserved,
      ),
      now(overrides),
    );

  it('draws the count and the highest severity of a live node of a current flow, and nothing else of the record', () => {
    const scene = drawn([
      centre({ count: 3, severity: 'warning', evidence: ['not a badge'] }),
      child({ count: 1, severity: 'error' }),
    ]);
    expect(canvasOf(scene, 'web').findings).toStrictEqual({ count: 3, severity: 'warning' });
    expect(canvasOf(scene, 'web-1').findings).toStrictEqual({ count: 1, severity: 'error' });
    expect(inspected(scene, 'deployments', 'web')?.findings).toBe(canvasOf(scene, 'web').findings);
    expect(inspected(scene, 'pods', 'web-1')?.findings).toBe(canvasOf(scene, 'web-1').findings);
  });

  it('draws each of the hub’s six steps as the hub says it, none folded into another', () => {
    for (const step of ['fatal', 'error', 'warning', 'info', 'debug', 'trace'] as const) {
      expect(canvasOf(drawn([centre({ count: 2, severity: step })]), 'web').findings).toStrictEqual(
        { count: 2, severity: step },
      );
    }
  });

  it.each([
    ['a zero count', { count: 0, severity: 'error' }],
    ['a negative count', { count: -1, severity: 'error' }],
    ['a fractional count', { count: 1.5, severity: 'error' }],
    ['a count beyond the safe integers', { count: 2 ** 53, severity: 'error' }],
    ['a count that is text', { count: '2', severity: 'error' }],
    ['a count that is an object', { count: { valueOf: () => 2 }, severity: 'error' }],
    ['no count', { severity: 'error' }],
    ['no severity', { count: 2 }],
    ['a severity none of the six', { count: 2, severity: 'critical' }],
    ['a severity in other letters', { count: 2, severity: 'ERROR' }],
    [
      'a severity that is an object saying "error"',
      { count: 2, severity: { toString: () => 'error' } },
    ],
    ['null', null],
    ['text', 'error'],
    ['facts only on its prototype', Object.create({ count: 2, severity: 'error' }) as unknown],
  ])('draws nothing for %s', (_, findings) => {
    const scene = drawn([centre(findings), child(findings)]);
    expect(canvasOf(scene, 'web')).not.toHaveProperty('findings');
    expect(canvasOf(scene, 'web-1')).not.toHaveProperty('findings');
    expect(inspected(scene, 'deployments', 'web')).not.toHaveProperty('findings');
  });

  const reported = { count: 2, severity: 'error' };
  const withheld: ReadonlyArray<readonly [string, Partial<SceneOptions>]> = [
    ['is not asked for live status', { liveStatus: false }],
    ['says nothing of live status', { liveStatus: undefined }],
    ['keeps recorded status only', { liveStatus: false, recordedStatus: true }],
    ['has no guard for the steps of the scale', { isSeverity: undefined }],
    ['is a comparison', { marks: { nodes: new Map(), edges: new Map() } }],
    ['is rings', { layout: undefined }],
  ];

  it.each(withheld)('draws none when the read %s', (_, overrides) => {
    const scene = drawn([centre(reported), child(reported)], overrides);
    expect(scene.nodes.some((held) => held.findings !== undefined)).toBe(false);
    expect([...scene.byId.values()].some((held) => held.findings !== undefined)).toBe(false);
  });

  it('draws none for what is not live and observed in a read that is current', () => {
    const neighbours: readonly ReadNode[] = [
      child(reported, { state: 'removed' }),
      child(reported, { state: 'historical' }),
      child(reported, { unresolved: true }),
    ];
    for (const second of neighbours) {
      const scene = drawn([centre(reported), second]);
      expect(canvasOf(scene, 'web').findings).toStrictEqual(reported);
      expect(canvasOf(scene, 'web-1')).not.toHaveProperty('findings');
      expect(inspected(scene, 'pods', 'web-1')).not.toHaveProperty('findings');
    }

    const last = drawn([centre(reported), child(reported)], {}, [{ type: 'pods', scope: '' }]);
    expect(canvasOf(last, 'web').findings).toStrictEqual(reported);
    expect(canvasOf(last, 'web-1')).not.toHaveProperty('findings');
  });

  it('draws none anywhere when the centre is not live and observed', () => {
    for (const [first, unobserved] of [
      [centre(reported, { state: 'removed' }), []],
      [centre(reported, { state: 'historical' }), []],
      [centre(reported), [{ type: 'deployments', scope: '' }]],
    ] as const) {
      const scene = drawn([first, child(reported)], {}, unobserved);
      expect(scene.nodes.some((held) => held.findings !== undefined)).toBe(false);
      expect([...scene.byId.values()].some((held) => held.findings !== undefined)).toBe(false);
    }

    const stub: ReadNode = {
      resource: {
        pluginID: 'acme',
        route: { connection: 'north' },
        addressKey: key('deployments', 'hidden'),
      },
      depth: 0,
      state: 'live',
      unresolved: false,
      stub: { plugin: 'acme', type: 'deployments' },
    };
    const withStub = sceneOf(read([stub, child(reported)], [owns(0, 1)]), now());
    expect(withStub.nodes.some((held) => held.findings !== undefined)).toBe(false);
  });
});

describe('what a live signal may check against its catalogue', () => {
  it('holds the declarations with a threshold by exact fact, even where no value was recorded, only for a current read', () => {
    const scene = sceneOf(FAMILY, now());
    const alerts = inspected(scene, 'pods', 'web-3')?.signalAlerts;
    expect([...(alerts?.keys() ?? [])]).toEqual(['restarts']);
    expect(alerts?.get('restarts')).toEqual({ fact: 'restarts', attentionAbove: 0 });
    // A declaration without a threshold is no alert.
    expect(inspected(scene, 'deployments', 'web')).not.toHaveProperty('signalAlerts');

    for (const overrides of [
      { liveStatus: false },
      { liveStatus: undefined },
      { liveStatus: false, recordedStatus: true },
      { marks: { nodes: new Map(), edges: new Map() } },
    ] satisfies Partial<SceneOptions>[]) {
      expect(
        [...sceneOf(FAMILY, now(overrides)).byId.values()].some(
          (held) => held.signalAlerts !== undefined,
        ),
      ).toBe(false);
    }
  });

  it('holds none for a node that is not live and observed, or in a flow whose centre is not', () => {
    const pods = [
      node('pods', 'known', 1, { attributes: {} }),
      node('pods', 'removed', 1, { state: 'removed', attributes: {} }),
      node('pods', 'replaced', 1, { state: 'historical', attributes: {} }),
    ];
    const links = pods.map((_, index) => owns(0, index + 1));
    const scene = sceneOf(read([WEB, ...pods], links), now());
    expect([...(inspected(scene, 'pods', 'known')?.signalAlerts?.keys() ?? [])]).toEqual([
      'restarts',
    ]);
    expect(inspected(scene, 'pods', 'removed')).not.toHaveProperty('signalAlerts');
    expect(inspected(scene, 'pods', 'replaced')).not.toHaveProperty('signalAlerts');

    const unobserved = sceneOf(read([WEB, ...pods], links, [{ type: 'pods', scope: '' }]), now());
    expect([...unobserved.byId.values()].some((held) => held.signalAlerts !== undefined)).toBe(
      false,
    );

    const gone = node('deployments', 'web', 0, { state: 'removed', attributes: {} });
    const orphaned = sceneOf(read([gone, ...pods], links), now());
    expect([...orphaned.byId.values()].some((held) => held.signalAlerts !== undefined)).toBe(false);
  });

  it('claims a fact for its first declaration, and keeps declarations the card has no room to show', () => {
    const target = { provider: 'acme', type: 'pods' };
    const graph: GraphHints = {
      types: [
        {
          target,
          chips: [
            { fact: 'a' },
            { fact: 'b', attentionAbove: 5 },
            { fact: 'c' },
            { fact: 'd' },
            { fact: 'e', attentionAbove: 1 },
          ],
        },
        {
          target,
          chips: [
            { fact: 'a', attentionAbove: 2 },
            { fact: 'b', attentionAbove: 9 },
          ],
        },
      ],
    };
    const facts = { a: 1, b: 1, c: 1, d: 1, e: 1 };
    expect(nodeHint(graph, facts, formatUnit)?.chips?.map(({ id }) => id)).toEqual([
      'a',
      'b',
      'c',
      'd',
    ]);
    expect(nodeHint(graph, facts, formatUnit)).not.toHaveProperty('signalAlerts');

    const hint = nodeHint(graph, facts, formatUnit, true);
    expect(hint?.chips?.map(({ id }) => id)).toEqual(['a', 'b', 'c', 'd']);
    const alerts: ReadonlyMap<string, GraphChipHint> | undefined = hint?.signalAlerts;
    expect([...(alerts ?? [])]).toEqual([
      ['b', { fact: 'b', attentionAbove: 5 }],
      ['e', { fact: 'e', attentionAbove: 1 }],
    ]);
    // The facts need not be in the history for a signal to be measured.
    expect([...(nodeHint(graph, undefined, formatUnit, true)?.signalAlerts?.keys() ?? [])]).toEqual(
      ['b', 'e'],
    );
  });
});

describe('what a scene keeps of a resource that is gone', () => {
  it('keeps neither the host’s chips, nor findings, nor signal declarations of what it no longer reads', () => {
    const before = sceneOf(
      read(
        [
          WEB,
          node('pods', 'web-1', 1, {
            attributes: { role: 'primary', restarts: 2 },
            findings: { count: 2, severity: 'error' },
          }),
        ],
        [owns(0, 1)],
      ),
      now(),
    );
    const held = ghostOf(before, key('pods', 'web-1'));
    expect(canvasOf(before, 'web-1')).toMatchObject({
      chips: [{ id: 'restarts' }, { id: 'role' }],
      findings: { count: 2, severity: 'error' },
    });
    expect(held).toBeDefined();

    const after = sceneOf(read([WEB]), now());
    const gone = held === undefined ? undefined : withGhost(after, held, WORDS);
    expect(gone?.nodes.find(({ label }) => label === 'web-1')).toMatchObject({
      state: 'removed',
      live: false,
    });
    expect(gone?.nodes.find(({ label }) => label === 'web-1')).not.toHaveProperty('chips');
    expect(gone?.nodes.find(({ label }) => label === 'web-1')).not.toHaveProperty('findings');

    const record = gone?.byId.get(key('pods', 'web-1'));
    expect(record).toMatchObject({ state: 'removed', unobserved: false, unresolved: false });
    expect(record?.resource.reference.address.id).toBe('web-1');
    for (const field of ['chips', 'findings', 'signalAlerts']) {
      expect(record).not.toHaveProperty(field);
    }

    // What was drawn is still what the earlier scene says: nothing was changed in place.
    expect(before.byId.get(key('pods', 'web-1'))).toMatchObject({
      chips: [{ id: 'restarts' }, { id: 'role' }],
      findings: { count: 2, severity: 'error' },
    });
  });

  it('draws no finding or chip of an earlier read in the scene of the next one', () => {
    const first = sceneOf(
      read(
        [
          WEB,
          node('pods', 'web-1', 1, {
            attributes: { restarts: 2 },
            findings: { count: 2, severity: 'error' },
          }),
        ],
        [owns(0, 1)],
      ),
      now(),
    );
    const next = sceneOf(
      read([WEB, node('pods', 'web-1', 1, { attributes: {} })], [owns(0, 1)]),
      now(),
    );
    expect(canvasOf(first, 'web-1')).toMatchObject({
      findings: { count: 2 },
      chips: [{ id: 'restarts' }],
    });
    expect(canvasOf(next, 'web-1')).not.toHaveProperty('findings');
    expect(canvasOf(next, 'web-1')).not.toHaveProperty('chips');
    expect(inspected(next, 'pods', 'web-1')).not.toHaveProperty('chips');
    expect(inspected(next, 'pods', 'web-1')).not.toHaveProperty('findings');
  });
});

describe('the facts a flow asks the host for', () => {
  const base = ['status', 'statusRole'];
  const host = ['displayName', 'restarts', 'readyReplicas', 'desiredReplicas', 'createdAt'];

  it('adds the host facts after status, and the time of the status last, only for a flow', () => {
    expect(graphHintAttributes(undefined, true, undefined, undefined, true)).toEqual([
      ...base,
      ...host,
      'statusSince',
    ]);
    expect(graphHintAttributes(undefined, false, undefined, undefined, true)).toEqual(host);
    expect(graphHintAttributes(undefined, true)).toEqual(base);
    expect(graphHintAttributes(undefined, false)).toEqual([]);
  });

  it('asks for exactly what the chips say', () => {
    const asked = graphHintAttributes(undefined, false, undefined, undefined, true);
    const recorded = Object.fromEntries(
      asked.map((name) => [name, name === 'createdAt' ? AT - 1_000 : 2]),
    );
    const chips = graphChips(recorded, undefined, chipWords, picture);
    expect(chips?.map(({ text }) => text)).toEqual(['2 restarts', '2/2 ready', 'age 1 s']);
  });

  it('leaves every explicit projection its place, and its facts are not asked twice', () => {
    const asked = graphVisuals([
      [
        POD,
        {
          types: [
            {
              target: POD,
              when: [{ field: 'owner', op: 'present' }],
              groupBy: { fact: 'zone' },
              chips: [{ fact: 'createdAt' }, { fact: 'role' }, { fact: 'restarts' }],
            },
          ],
        },
      ],
    ]);
    expect(graphHintAttributes(undefined, true, read([node('pods', 'a', 0)]), asked, true)).toEqual(
      [
        ...base,
        'owner',
        'zone',
        'createdAt',
        'role',
        'restarts',
        'displayName',
        'readyReplicas',
        'desiredReplicas',
        'statusSince',
      ],
    );
  });

  it('fills only the places that are left, in a fixed order, and never asks for more than sixteen', () => {
    const asking = (declared: number) => {
      const chips = Array.from({ length: declared }, (_, index) => ({ fact: `p${String(index)}` }));
      return graphHintAttributes(
        undefined,
        true,
        read([node('pods', 'a', 0)]),
        graphVisuals([[POD, { types: [{ target: POD, chips }] }]]),
        true,
      );
    };
    const own = (count: number) => [
      ...base,
      ...Array.from({ length: count }, (_, index) => `p${String(index)}`),
    ];

    expect(asking(14)).toEqual(own(14));
    expect(asking(13)).toEqual([...own(13), 'displayName']);
    expect(asking(12)).toEqual([...own(12), 'displayName', 'restarts']);
    expect(asking(11)).toEqual([...own(11), ...host.slice(0, 3)]);
    expect(asking(9)).toEqual([...own(9), ...host]);
    expect(asking(8)).toEqual([...own(8), ...host, 'statusSince']);
    for (let declared = 0; declared < 20; declared += 1) {
      expect(asking(declared).length).toBeLessThanOrEqual(16);
    }
  });

  it('does not ask differently for what it has read, only for the types it saw', () => {
    const asked = graphVisuals([[POD, { types: [{ target: POD, chips: [{ fact: 'role' }] }] }]]);
    const empty = read([node('pods', 'a', 0), node('deployments', 'b', 1)]);
    const filled = read([
      node('pods', 'a', 0, {
        attributes: { role: 'primary', restarts: 9, readyReplicas: 1, createdAt: AT },
      }),
      node('deployments', 'b', 1, { attributes: { readyReplicas: 2 } }),
    ]);
    expect(graphHintAttributes(undefined, true, filled, asked, true)).toEqual(
      graphHintAttributes(undefined, true, empty, asked, true),
    );
  });
});
