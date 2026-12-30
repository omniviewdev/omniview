import type {
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { askId, type LinkedAnswer, type LinkedWant } from './extensionLinked';

const point = 'owner/tabs';
const tabs = {
  id: 'tabs',
  kind: 'view',
  protocol: 'owner/item@1',
  fields: { kind: 'string' },
  placement: 'detail-tab',
  label: 'Detail',
  contract: { package: '@unit/points', version: '1.0.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const related = {
  id: 'related',
  label: 'Related',
  kind: 'view',
  protocol: 'owner/item@1',
  fields: { kind: 'string' },
  requests: ['kind'],
  linked: { kinds: ['groups'] },
} as const satisfies ExtensionOffer;
const plain = { ...related, id: 'plain', label: 'Plain', linked: undefined } as const;

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: ExtensionManifest['bindings'],
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: 'one',
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
  };
}

const owner = source('owner', [tabs], [], []);
const peer = source(
  'peer',
  [],
  [related, plain],
  [
    { offer: 'related', target: point, when: [{ linked: 'volumes' }] },
    { offer: 'plain', target: point },
  ],
);
const visit = {};
/** What the host answered: the kinds the subject is linked to, and no rows but those asked about. */
const coverage = {
  partial: false,
  unobserved: [],
  unobservedTotal: 0,
  historyStart: '',
  beforeHistoryStart: false,
  skipped: [],
};
const ready = (kinds: readonly string[], refused?: string): LinkedAnswer => ({
  state: 'ready',
  asks: new Map(
    ['groups', 'volumes'].map((kind) => [
      askId([kind], undefined, false),
      {
        linked: kinds.includes(kind) ? ('yes' as const) : ('no' as const),
        truncated: false,
        coverage,
        rows: [],
        targets: new Map(),
        ...(kind === refused ? { refused } : {}),
      },
    ]),
  ),
});

async function placed() {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, peer]);
  const placement = authority.setPlacement(
    {},
    {
      point,
      owner: 'owner',
      placement: 'detail-tab',
      ready: true,
      visible: true,
      subject: 'owner',
      connection: 'west',
      visit,
      scopeKey: 'first',
      context: { kind: 'item' },
    },
  )!;
  const offers = () => authority.eligible(placement).map((binding) => binding.offer);
  const [{ load }] = authority.linkedWants(visit) as [LinkedWant];
  const read = (answer: LinkedAnswer) => {
    authority.setLinked(visit, 'peer', load, answer);
  };

  return { authority, placement, offers, read, load };
}

describe('offers that read links', () => {
  it('wants one read of the contributor, with an ask for what the offer names and one for its condition, for the visit that is placed', async () => {
    const { authority, load } = await placed();
    expect(authority.linkedWants(visit)).toStrictEqual([
      {
        contributor: 'peer',
        load,
        asks: [
          { id: askId(['groups'], undefined, false), kinds: ['groups'] },
          { id: askId(['volumes'], undefined, false), kinds: ['volumes'] },
        ],
      },
    ]);
    expect(authority.linkedWants({})).toEqual([]);
  });

  it('holds a condition on a link only once the read says the subject has one', async () => {
    const { offers, read } = await placed();
    expect(offers()).toEqual(['peer/plain']);

    read(ready(['volumes']));
    expect(offers()).toEqual(['peer/plain', 'peer/related']);
    read(ready(['groups']));
    expect(offers(), 'the link of the condition is gone').toEqual(['peer/plain']);
  });

  it('retires a shown offer whose link is gone, and keeps one whose rows alone changed', async () => {
    const { authority, placement, read } = await placed();
    read(ready(['volumes']));
    const binding = authority.eligible(placement).find((one) => one.offer === 'peer/related')!;
    const demand = authority.beginDemand(placement, binding)!;
    expect(authority.linkedOf(demand)).toMatchObject({ state: 'ready' });
    read(ready(['volumes', 'groups']));
    expect(demand.signal.aborted).toBe(false);
    read(ready([]));
    expect(demand.signal.aborted).toBe(true);
  });

  it('takes no answer of one load of a contributor for another, and withdraws what was read of a subject that is gone', async () => {
    const { authority, offers, load } = await placed();
    authority.setLinked(visit, 'peer', 'replaced', ready(['volumes']));
    expect(offers(), 'a late reply of a load that was replaced').toEqual(['peer/plain']);
    authority.setLinked(visit, 'peer', load, ready(['volumes']));
    expect(offers()).toEqual(['peer/plain', 'peer/related']);
    authority.clearLinked(visit);
    expect(offers()).toEqual(['peer/plain']);
  });

  it('says to the person that the page’s plugin does not share a type an offer reads, and nothing of a plugin the page is not of', async () => {
    const lending = source(
      'peer',
      [],
      [
        { ...related, linked: { of: 'owner', kinds: ['groups'] } },
        { ...plain, linked: { of: 'third', kinds: ['volumes'] } },
      ],
      [
        { offer: 'related', target: point },
        { offer: 'plain', target: point },
      ],
    );
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, lending]);
    const placement = authority.setPlacement(
      {},
      {
        point,
        owner: 'owner',
        placement: 'detail-tab',
        ready: true,
        visible: true,
        subject: 'owner',
        connection: 'west',
        visit,
        scopeKey: 'first',
        context: { kind: 'item' },
      },
    )!;
    authority.eligible(placement);
    const [{ load, asks }] = authority.linkedWants(visit) as [LinkedWant];
    expect(asks.map(({ of, kinds }) => [of, kinds])).toEqual([
      ['third', ['volumes']],
      ['owner', ['groups']],
    ]);
    authority.setLinked(visit, 'peer', load, {
      state: 'ready',
      asks: new Map(
        asks.map(({ id, kinds }) => [
          id,
          {
            linked: 'no' as const,
            truncated: false,
            coverage,
            rows: [],
            targets: new Map(),
            notLent: kinds,
          },
        ]),
      ),
    });

    expect(
      [...authority.diagnostics.getSnapshot().records.values()].map((one) => one.failure?.message),
    ).toEqual(['owner does not share groups.']);
  });

  it('says at a point of the host too that the page’s plugin does not share a type, though the point is the host’s', async () => {
    const card = {
      id: 'card',
      label: 'Card',
      kind: 'section',
      protocol: 'host/resource-section@1',
      requests: [],
      linked: { of: 'owner', kinds: ['groups'] },
    } as const satisfies ExtensionOffer;
    const lending = source(
      'peer',
      [],
      [card],
      [{ offer: 'card', target: 'host/resource-section' }],
    );
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, lending]);
    const placement = authority.setPlacement(
      {},
      {
        point: 'host/resource-section',
        owner: 'host',
        placement: 'resource-section',
        ready: true,
        visible: true,
        subject: 'owner',
        connection: 'west',
        visit,
        scopeKey: 'first',
        context: { plugin: 'owner', connection: 'west' },
      },
    )!;
    authority.eligible(placement);
    const [{ load, asks }] = authority.linkedWants(visit) as [LinkedWant];
    authority.setLinked(visit, 'peer', load, {
      state: 'ready',
      asks: new Map(
        asks.map(({ id, kinds }) => [
          id,
          {
            linked: 'no' as const,
            truncated: false,
            coverage,
            rows: [],
            targets: new Map(),
            notLent: kinds,
          },
        ]),
      ),
    });

    expect(
      [...authority.diagnostics.getSnapshot().records.values()].map((one) => one.failure?.message),
    ).toEqual(['owner does not share groups.']);
  });

  it('records no fault of an offer some of whose types are shared, and takes what it said once a later answer says nothing of them', async () => {
    const lending = source(
      'peer',
      [],
      [
        { ...related, linked: { of: 'owner', kinds: ['groups', 'volumes'] } },
        { ...plain, linked: { of: 'owner', kinds: ['volumes'] } },
      ],
      [
        { offer: 'related', target: point },
        { offer: 'plain', target: point },
      ],
    );
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, lending]);
    const placement = authority.setPlacement(
      {},
      {
        point,
        owner: 'owner',
        placement: 'detail-tab',
        ready: true,
        visible: true,
        subject: 'owner',
        connection: 'west',
        visit,
        scopeKey: 'first',
        context: { kind: 'item' },
      },
    )!;
    authority.eligible(placement);
    const [{ load, asks }] = authority.linkedWants(visit) as [LinkedWant];
    const said = () =>
      [...authority.diagnostics.getSnapshot().records.values()].map((one) => [
        one.offer,
        one.failure?.message,
      ]);
    authority.setLinked(visit, 'peer', load, {
      state: 'ready',
      asks: new Map(
        asks.map(({ id, kinds }) => [
          id,
          {
            linked: 'no' as const,
            truncated: false,
            coverage,
            rows: [],
            targets: new Map(),
            notLent: kinds.filter((kind) => kind === 'volumes'),
          },
        ]),
      ),
    });

    expect(said()).toEqual([['peer/plain', 'owner does not share volumes.']]);
    authority.setLinked(visit, 'peer', load, { state: 'not-recorded' });
    expect(said()).toEqual([]);
  });

  it('asks for, and holds, a condition on a type of the page’s plugin for an offer that reads none itself', async () => {
    const lending = source(
      'peer',
      [],
      [plain],
      [{ offer: 'plain', target: point, when: [{ linked: 'groups', of: 'owner' }] }],
    );
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, lending]);
    const placement = authority.setPlacement(
      {},
      {
        point,
        owner: 'owner',
        placement: 'detail-tab',
        ready: true,
        visible: true,
        subject: 'owner',
        connection: 'west',
        visit,
        scopeKey: 'first',
        context: { kind: 'item' },
      },
    )!;
    const offers = () => authority.eligible(placement).map((binding) => binding.offer);
    offers();
    const [{ load, asks }] = authority.linkedWants(visit) as [LinkedWant];
    expect(asks.map(({ of, kinds }) => [of, kinds])).toEqual([['owner', ['groups']]]);
    authority.setLinked(visit, 'peer', load, {
      state: 'ready',
      asks: new Map(
        asks.map(({ id }) => [
          id,
          { linked: 'yes' as const, truncated: false, coverage, rows: [], targets: new Map() },
        ]),
      ),
    });

    expect(offers()).toEqual(['peer/plain']);
  });

  it('says to the person whose type an offer reads and a condition tests, when it is not the contributor’s', async () => {
    const lending = source(
      'peer',
      [],
      [{ ...related, linked: { of: 'owner', kinds: ['groups'] } }],
      [{ offer: 'related', target: point, when: [{ linked: 'volumes', of: 'owner' }] }],
    );
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, lending]);

    expect(authority.extensions('peer')?.offers[0]).toMatchObject({
      linked: ['groups of owner'],
      when: 'linked to volumes of owner',
    });
  });

  it('gives a point of another plugin that reads no links no offer that does', async () => {
    const menu = {
      ...tabs,
      id: 'menu',
      kind: 'view',
      placement: 'sidebar',
      label: 'Menu',
    } as unknown as ExtensionPoint;
    const external = source(
      'peer',
      [],
      [related, plain],
      [
        { offer: 'related', target: 'owner/menu' },
        { offer: 'plain', target: 'owner/menu' },
      ],
    );
    const authority = new ExtensionAuthority();
    await authority.replaceSources([source('owner', [menu], [], []), external]);
    const placement = authority.setPlacement(
      {},
      {
        point: 'owner/menu',
        owner: 'owner',
        placement: 'sidebar',
        ready: true,
        visible: true,
        subject: 'owner',
        connection: 'west',
        visit: {},
        context: { kind: 'item' },
      },
    );
    expect(authority.eligible(placement!).map((binding) => binding.offer)).toEqual(['peer/plain']);
  });

  it('says of an offer whose condition names a type its plugin does not have, and holds nothing for it', async () => {
    const { authority, offers, read } = await placed();
    read(ready([], 'volumes'));
    expect(offers()).toEqual(['peer/plain']);
    expect(
      [...authority.diagnostics.getSnapshot().records.values()].map((one) => one.failure?.message),
    ).toEqual(['volumes is no type of peer: nothing is linked through it.']);
  });

  it('forgets the refusal of an offer once the host answers it', async () => {
    const { authority, offers, read } = await placed();
    read(ready([], 'volumes'));
    expect(authority.diagnostics.getSnapshot().records.size).toBe(1);
    read(ready(['volumes']));
    expect(offers()).toEqual(['peer/plain', 'peer/related']);
    expect(
      [...authority.diagnostics.getSnapshot().records.values()].map((one) => one.failure?.message),
    ).toEqual([]);
  });
});
