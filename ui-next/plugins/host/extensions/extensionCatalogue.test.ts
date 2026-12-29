import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ExtensionAuthority,
  type CatalogueEntry,
  type ExtensionOutlet,
  type ExtensionSource,
} from './extensionAuthority';
// The reader of a manifest with a condition comes in a chunk of its own: its load is no part of a test's time.
import '../../../../packages/omniviewdev-runtime/src/ui/extensions/newer';

const point = 'owner/tabs';
const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
const definition = {
  protocol: 'owner/item@1',
  kind: 'view',
  fields: { kind: 'string', tag: 'string' },
  optional: ['tag'],
} as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: locator,
} as const satisfies ExtensionPoint;
const offer = {
  ...definition,
  id: 'detail',
  label: 'Detail',
  requests: ['kind'],
} as const satisfies ExtensionOffer;
const edge: ExtensionEdge = { offer: 'detail', target: point };
const panel = { kind: 'view', protocol: 'owner/panel@1', fields: {} } as const;
const side = {
  ...panel,
  id: 'side',
  placement: 'sidebar',
  label: 'Side panels',
  contract: { ...locator, export: 'side' },
} as const satisfies ExtensionPoint;

type Named = Partial<Pick<ExtensionSource, 'name' | 'version' | 'ordinaryReady' | 'generation'>>;
function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  named: Named = {},
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: 'one',
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    ...named,
  };
}

const owner = source('owner', [tabs], [], [], { name: 'Owner', version: '2.0.0' });
const peer = source('peer', [], [offer], [edge], { name: 'Peer', version: '0.4.0' });
const visit = {};
const outlet = (patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet => ({
  point,
  owner: 'owner',
  placement: 'detail-tab',
  ready: true,
  visible: true,
  subject: 'item',
  connection: 'west',
  visit,
  scopeKey: 'first-incarnation',
  context: { kind: 'item' },
  ...patch,
});
const entriesOf = (a: ExtensionAuthority, name = point): readonly CatalogueEntry[] =>
  a.catalogue().points.find((p) => p.point === name)?.entries ?? [];
const states = (entries: readonly CatalogueEntry[]) => entries.map((e) => [e.offer, e.state]);

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  vi.restoreAllMocks();
});

describe('the catalogue', () => {
  it('lists every point a running plugin declares with its owner, version and published fields, and each offer bound to it in host order', async () => {
    const a = new ExtensionAuthority();
    const second = source('aaa', [], [{ ...offer, label: 'Other' }], [edge], { name: 'Aaa' });
    await a.replaceSources([peer, owner, second]);
    // The host declares points of its own, which no plugin offers to here: they come first, as the owner `host` sorts before any plugin's.
    const own = a.catalogue().points.filter((candidate) => candidate.owner === 'host');
    expect(
      own.map((candidate) => [
        candidate.point,
        candidate.label,
        candidate.placement,
        candidate.protocol,
        candidate.entries.length,
      ]),
    ).toEqual([
      [
        'host/connection-panel',
        'Connection panel',
        'connection-panel',
        'host/connection-panel@1',
        0,
      ],
      ['host/list-column', 'List column', 'list-column', 'host/column@1', 0],
      ['host/resource-item', 'Resource item', 'resource-item', 'host/resource-item@1', 0],
      ['host/resource-panel', 'Resource panel', 'resource-panel', 'host/resource-panel@1', 0],
      [
        'host/resource-section',
        'Resource section',
        'resource-section',
        'host/resource-section@1',
        0,
      ],
      ['host/resource-tab', 'Resource tab', 'resource-tab', 'host/resource-tab@1', 0],
      ['host/status-bar', 'Status bar', 'status-bar', 'host/status-item@1', 0],
      ['host/top-bar', 'Top bar', 'top-bar', 'host/top-item@1', 0],
    ]);
    expect({
      ...a.catalogue(),
      points: a.catalogue().points.filter((candidate) => candidate.owner !== 'host'),
    }).toEqual({
      points: [
        {
          point,
          owner: 'owner',
          version: '2.0.0',
          label: 'Detail tabs',
          placement: 'detail-tab',
          protocol: 'owner/item@1',
          fields: ['kind', 'tag'],
          entries: [
            { point, offer: 'aaa/detail', label: 'Other', state: 'active', sentence: '' },
            {
              point,
              offer: 'peer/detail',
              label: 'Detail',
              version: '0.4.0',
              state: 'active',
              sentence: '',
            },
          ],
        },
      ],
      waiting: [],
      refusedSources: new Map(),
      newer: new Map(),
      notRunning: [],
    });
    a.dispose();
  });

  it('lists a card at a point of a resource as active, as the tab, menu item and bar item of the host are', async () => {
    const offers = [
      {
        id: 'tab',
        label: 'Tab',
        kind: 'view',
        protocol: 'host/resource-tab@1',
        requests: ['type'],
      },
      {
        id: 'run',
        label: 'Run',
        kind: 'menu',
        protocol: 'host/resource-item@1',
        requests: [],
        action: { kind: 'info' },
      },
      {
        id: 'card',
        label: 'Card',
        kind: 'section',
        protocol: 'host/resource-section@1',
        requests: [],
      },
      { id: 'pulse', label: 'Pulse', kind: 'item', protocol: 'host/status-item@1', requests: [] },
    ] as const satisfies readonly ExtensionOffer[];
    const bound = [
      { offer: 'tab', target: 'host/resource-tab' },
      { offer: 'run', target: 'host/resource-item' },
      { offer: 'card', target: 'host/resource-section' },
      { offer: 'pulse', target: 'host/status-bar' },
    ];
    const a = new ExtensionAuthority();
    await a.replaceSources([source('peer', [], offers, bound, { name: 'Peer' })]);
    expect(states(entriesOf(a, 'host/resource-section'))).toEqual([['peer/card', 'active']]);
    expect([
      ...states(entriesOf(a, 'host/resource-tab')),
      ...states(entriesOf(a, 'host/resource-item')),
    ]).toEqual([
      ['peer/tab', 'active'],
      ['peer/run', 'active'],
    ]);
    expect(states(entriesOf(a, 'host/status-bar'))).toEqual([['peer/pulse', 'active']]);
    a.dispose();
  });

  it('says of a panel of a connection that it is active, as one of a resource', async () => {
    const offers = [
      {
        id: 'limits',
        label: 'Limits',
        kind: 'view',
        protocol: 'host/connection-panel@1',
        requests: [],
        size: 'small',
      },
    ] as const satisfies readonly ExtensionOffer[];
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source(
        'peer',
        [],
        offers,
        [
          {
            offer: 'limits',
            target: 'host/connection-panel',
            when: [{ serves: [{ provider: 'acme', type: 'widgets:/cogs' }] }],
          },
        ],
        { name: 'Peer' },
      ),
    ]);
    expect(
      entriesOf(a, 'host/connection-panel').map((entry) => [entry.state, entry.sentence]),
    ).toEqual([['active', '']]);
    a.dispose();
  });

  it('lists at most 8 columns of one plugin on a list, and says of the rest that they are over the limit', async () => {
    const offers = Array.from({ length: 9 }, (_, index) => ({
      id: `c${String(index)}`,
      label: `C${String(index)}`,
      kind: 'cell' as const,
      protocol: 'host/column@1' as const,
      requests: [] as const,
      value: { label: `l${String(index)}` },
    }));
    const when = [{ type: [{ provider: 'acme', type: 'widgets:/cogs' }] }];
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source(
        'peer',
        [],
        offers,
        offers.map(({ id }) => ({ offer: id, target: 'host/list-column', when })),
        { name: 'Peer' },
      ),
    ]);
    expect(entriesOf(a, 'host/list-column').map((e) => e.state)).toEqual([
      ...Array.from({ length: 8 }, () => 'active'),
      'over',
    ]);
    a.dispose();
  });

  it('says each refusal, wait and failure short, from the parts of the sentence, so that a name that is also a word or a protocol is never cut out of it', async () => {
    const a = new ExtensionAuthority();
    const same = source(
      'older',
      [],
      [{ ...offer, fields: { kind: 'string' }, optional: undefined }],
      [edge],
      { name: 'it' },
    );
    const other = source('newer', [], [{ ...offer, protocol: 'owner/item@2' }], [edge], {
      name: 'the',
    });
    await a.replaceSources([source('owner', [tabs], [], [], { name: 'owner' }), same, other]);
    expect(entriesOf(a).map((e) => [e.offer, e.brief])).toEqual([
      [
        'newer/detail',
        { problem: 'It was built for owner/item@2; the owner now declares owner/item@1.' },
      ],
      [
        'older/detail',
        {
          problem:
            'It was built for a different definition of owner/item@1 than the owner declares.',
          remedy: "Rebuild it against the owner's current contract.",
        },
      ],
    ]);
    expect(entriesOf(a)[1]?.sentence).toBe(
      "it › Detail was built for a different definition of owner/item@1 than owner declares. Rebuild it against owner's current contract.",
    );
    a.dispose();
    const b = new ExtensionAuthority();
    await b.replaceSources([source('owner', [tabs], [], [], { name: 'owner' }), peer]);
    const [binding] = b.point(point);
    b.diagnostics.failed(binding, 'render', new Error('owner/item@1 is not the owner'));
    expect(entriesOf(b)[0]).toMatchObject({
      state: 'failed',
      brief: { problem: 'It failed: owner/item@1 is not the owner' },
    });
    b.dispose();
    const c = new ExtensionAuthority();
    await c.replaceSources([peer]);
    expect(c.catalogue().waiting[0]?.brief).toEqual({
      problem: 'It is waiting for the owner to declare tabs.',
    });
    c.dispose();
    // The owner is here and has no such point: nothing says that one is coming.
    const d = new ExtensionAuthority();
    await d.replaceSources([source('owner', [], [], [], { name: 'owner' }), peer]);
    expect(d.catalogue().waiting[0]).toMatchObject({
      sentence: 'Peer › Detail was built for tabs, which owner does not declare.',
      brief: {
        problem: 'The owner does not declare tabs.',
        remedy: 'Update the owner or the extension: they were made for different versions.',
      },
    });
    d.dispose();
  });

  it('refuses an offer built for another definition than its owner declares, with a sentence that names both sides', async () => {
    const a = new ExtensionAuthority();
    const sameId = source(
      'older',
      [],
      [{ ...offer, fields: { kind: 'string' }, optional: undefined }],
      [edge],
      { name: 'Older' },
    );
    const otherId = source('newer', [], [{ ...offer, protocol: 'owner/item@2' }], [edge], {
      name: 'Newer',
    });
    await a.replaceSources([owner, sameId, otherId]);
    expect(entriesOf(a).map((e) => [e.offer, e.state, e.sentence])).toEqual([
      [
        'newer/detail',
        'refused',
        'Newer › Detail was built for owner/item@2; Owner now declares owner/item@1.',
      ],
      [
        'older/detail',
        'refused',
        "Older › Detail was built for a different definition of owner/item@1 than Owner declares. Rebuild Older against Owner's current contract.",
      ],
    ]);
    expect(a.point(point)).toEqual([]);
    a.dispose();
  });

  it('waits for an owner whose page is not ready and for a point that no running plugin declares', async () => {
    const a = new ExtensionAuthority();
    // The second offer is built for a point of a plugin that is not installed.
    const away = { ...offer, id: 'away', label: 'Away', protocol: 'absent/item@1' };
    const elsewhere = source(
      'peer',
      [],
      [offer, away],
      [edge, { offer: 'away', target: 'absent/panel' }],
      { name: 'Peer' },
    );
    await a.replaceSources([{ ...owner, ordinaryReady: false }, elsewhere]);
    expect(entriesOf(a).map((e) => [e.offer, e.state, e.sentence])).toEqual([
      ['peer/detail', 'waiting', 'Peer › Detail is waiting for Owner to finish loading its pages.'],
    ]);
    expect(a.catalogue().waiting).toEqual([
      {
        point: 'absent/panel',
        offer: 'peer/away',
        label: 'Away',
        state: 'waiting',
        sentence: 'Peer › Away is waiting for absent to declare panel.',
        brief: { problem: 'It is waiting for the owner to declare panel.' },
      },
    ]);
    a.setOrdinaryReady('owner', true);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    a.dispose();
  });

  it('lists a plugin whose manifest was refused with the host’s sentence, whoever refused it', async () => {
    const a = new ExtensionAuthority();
    const rows: ExtensionSource[] = [
      { ...peer, id: 'undecodable', manifest: '{"schemaVersion":1}' },
      {
        id: 'unreadable',
        generation: 'one',
        manifest: '',
        ordinaryReady: false,
        error: 'extensions.v2.json could not be read.',
      },
      owner,
      peer,
    ];
    await a.replaceSources(rows);
    expect([...a.catalogue().refusedSources]).toEqual([
      ['undecodable', 'Extension manifest schemaVersion: expected 2'],
      ['unreadable', 'extensions.v2.json could not be read.'],
    ]);
    await a.replaceSources([
      owner,
      {
        ...peer,
        manifest: JSON.stringify({
          ...(JSON.parse(peer.manifest) as Record<string, unknown>),
          bindings: [],
        }),
      },
    ]);
    expect([...a.catalogue().refusedSources]).toEqual([
      ['peer', 'Its extension manifest changed without a reload.'],
    ]);
    await a.replaceSources([owner, { ...peer, generation: 'two' }]);
    expect(a.catalogue().refusedSources.size).toBe(0);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    a.dispose();
  });

  it('says that an offer failed, from the diagnostics, until its step completes or it is replaced', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const [binding] = a.point(point);
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    expect(entriesOf(a)).toMatchObject([
      {
        offer: 'peer/detail',
        state: 'failed',
        sentence: 'Peer › Detail failed in Owner › Detail tabs: boom',
      },
    ]);
    a.diagnostics.timed(binding, 'render', 3);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    a.diagnostics.failed(binding, 'load', undefined, 'Its views module could not be read.');
    await a.replaceSources([owner, { ...peer, generation: 'two' }]);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    expect(a.diagnostics.getSnapshot().records.size).toBe(0);
    a.dispose();
  });

  it('draws a plugin’s own words, its name and its labels, through the host’s text gate', async () => {
    const a = new ExtensionAuthority();
    const evil = source(
      'older',
      [],
      [
        {
          ...offer,
          label: 'Evil\u202E detail\u001b[31m',
          fields: { kind: 'string' },
          optional: undefined,
        },
      ],
      [edge],
      { name: 'Ol\u200Bder' },
    );
    const fine = source('peer', [], [{ ...offer, label: 'Fine\u202E' }], [edge], { name: 'Peer' });
    await a.replaceSources([source('owner', [tabs], [], [], { name: 'Own\u202Eer' }), evil, fine]);
    expect(entriesOf(a).map((e) => [e.label, e.sentence])).toEqual([
      [
        'Evil detail',
        "Older › Evil detail was built for a different definition of owner/item@1 than Owner declares. Rebuild Older against Owner's current contract.",
      ],
      ['Fine', ''],
    ]);
    expect(a.sourceName('older')).toBe('Older');
    a.dispose();
  });

  it('records nothing for the old load of an offer that was rebuilt, however late its answer comes', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const [old] = a.point(point);
    await a.replaceSources([owner, { ...peer, generation: 'two' }]);
    const [fresh] = a.point(point);
    expect(fresh).not.toBe(old);
    a.diagnostics.failed(old, 'render', new Error('late'));
    a.diagnostics.timed(old, 'load', 5000);
    expect(a.diagnostics.getSnapshot().records.size).toBe(0);
    a.diagnostics.failed(fresh, 'render', new Error('now'));
    expect(entriesOf(a)).toMatchObject([
      { state: 'failed', sentence: 'Peer › Detail failed in Owner › Detail tabs: now' },
    ]);
    a.dispose();
  });

  it('answers what is refused from the index alone, with the sentences of the catalogue, as the same object until something changes', async () => {
    const a = new ExtensionAuthority();
    const older = source(
      'older',
      [],
      [{ ...offer, fields: { kind: 'string' }, optional: undefined }],
      [edge],
      { name: 'Older' },
    );
    const unreadable: ExtensionSource = {
      id: 'unreadable',
      generation: 'one',
      manifest: '',
      ordinaryReady: false,
      error: 'extensions.v2.json could not be read.',
    };
    await a.replaceSources([owner, older, unreadable]);
    const first = a.refusals();
    expect([...first.refusedSources]).toEqual([
      ['unreadable', 'extensions.v2.json could not be read.'],
    ]);
    expect(first.refusedOffers.map((e) => [e.offer, e.state])).toEqual([
      ['older/detail', 'refused'],
    ]);
    expect(first.refusedOffers).toEqual(entriesOf(a).filter((e) => e.state === 'refused'));
    expect(a.refusals()).toBe(first);
    await a.replaceSources([owner]);
    expect(a.refusals().refusedOffers).toEqual([]);
    expect(a.refusals().refusedSources.size).toBe(0);
    a.dispose();
  });
});

describe('what a limit left out', () => {
  const kind = { ...offer, requests: ['kind'] } as const satisfies ExtensionOffer;
  const crowd = (id: string, ids: readonly string[]): ExtensionSource =>
    source(
      id,
      [],
      ids.map((offerId) => ({ ...kind, id: offerId })),
      ids.map((offerId) => ({ target: point, offer: offerId })),
    );

  it('tells apart the two causes of an offer that is left out: past a contributor’s first 32 it is not looked at, past its limit it is never shown', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      crowd(
        'crowd',
        Array.from({ length: 34 }, (_, i) => `x${String(i).padStart(2, '0')}`),
      ),
    ]);
    const entries = entriesOf(a);
    expect(entries.slice(0, 3).map((e) => e.state)).toEqual(['active', 'active', 'active']);
    expect(
      entries
        .slice(3, 32)
        .every(
          (e) =>
            e.state === 'over' &&
            e.sentence ===
              'crowd › Detail is not shown in Owner › Detail tabs: crowd can show at most 3 of its offers there at a time, and Detail (x00), Detail (x01) and Detail (x02) come before it and apply wherever it does.',
        ),
    ).toBe(true);
    expect(entries.slice(32).map((e) => [e.offer, e.state, e.sentence])).toEqual([
      [
        'crowd/x32',
        'over',
        'crowd › Detail is not looked at in Owner › Detail tabs: crowd offers more than 32 there, and only the first 32 count.',
      ],
      [
        'crowd/x33',
        'over',
        'crowd › Detail is not looked at in Owner › Detail tabs: crowd offers more than 32 there, and only the first 32 count.',
      ],
    ]);
    a.dispose();
  });

  it('records an offer as never shown when as many offers of its contributor as the limit come before it and apply wherever it does, whatever its own condition, and names those', async () => {
    const ids = ['a1', 'a2', 'a3', 'a4', 'c1', 'c2'];
    const mixed = source(
      'peer',
      [],
      ids.map((id) => ({ ...kind, id })),
      ids.map((id) => ({
        target: point,
        offer: id,
        ...(id.startsWith('c') ? { when: [{ field: 'kind', equals: 'x' }] } : {}),
      })),
      { name: 'Peer' },
    );
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, mixed]);
    expect(states(entriesOf(a))).toEqual([
      ['peer/a1', 'active'],
      ['peer/a2', 'active'],
      ['peer/a3', 'active'],
      ['peer/a4', 'over'],
      ['peer/c1', 'over'],
      ['peer/c2', 'over'],
    ]);
    expect(entriesOf(a)[4].sentence).toBe(
      'Peer › Detail is not shown in Owner › Detail tabs: Peer can show at most 3 of its offers there at a time, and Detail (a1), Detail (a2) and Detail (a3) come before it and apply wherever it does.',
    );
    expect(entriesOf(a)[4]).toMatchObject({
      when: 'kind equals x',
      brief: { problem: expect.stringContaining('at most 3 of its offers') as string },
    });
    a.dispose();
  });

  it('says when an offer shows that only some places leave out, because the offers before it hold only where their conditions do, and calls none over that cannot be crowded', async () => {
    const x = [{ field: 'kind', equals: 'x' }];
    const ids = ['a1', 'a2', 'a3', 'd1', 'e1'];
    const gated = source(
      'peer',
      [],
      ids.map((id) => ({ ...kind, id })),
      ids.map((id) => ({
        target: point,
        offer: id,
        ...(id.startsWith('a')
          ? { when: x }
          : id === 'e1'
            ? { when: [{ field: 'kind', equals: 'y' }] }
            : {}),
      })),
      { name: 'Peer' },
    );
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, gated]);
    expect(entriesOf(a).map((e) => [e.offer, e.state, e.when])).toEqual([
      ['peer/a1', 'active', 'kind equals x'],
      ['peer/a2', 'active', 'kind equals x'],
      ['peer/a3', 'active', 'kind equals x'],
      ['peer/d1', 'active', 'fewer than 3 of the offers of its plugin before it apply'], // Where the three before it hold, the limit leaves it out.
      ['peer/e1', 'active', 'kind equals y'], // A thing of another kind than the three before it: they never hold where it does.
    ]);
    a.dispose();
  });

  it('is true to the placement in every place: no offer it calls over is ever shown, and no offer it says nothing of the limit for is left out where its own condition holds', async () => {
    // One contributor's offers in host order, with tests of two facts, and places that differ in both. The catalogue is made for no one place, so what it says of an offer must hold for all of them.
    const tests: ReadonlyArray<Readonly<Record<string, string>>> = [
      {},
      { kind: 'x' },
      { kind: 'x', tag: 'a' },
      { kind: 'y' },
      { tag: 'a' },
      { kind: 'x', tag: 'a' },
      { kind: 'y', tag: 'b' },
      { tag: 'a', kind: 'x' },
      {},
    ];
    const ids = tests.map((_, i) => `p${String(i)}`);
    const both = { ...offer, requests: ['kind', 'tag'] } as const satisfies ExtensionOffer;
    const mixed = source(
      'peer',
      [],
      ids.map((id) => ({ ...both, id })),
      ids.map((id, i) => ({
        target: point,
        offer: id,
        ...(Object.keys(tests[i]).length === 0
          ? {}
          : { when: Object.entries(tests[i]).map(([field, equals]) => ({ field, equals })) }),
      })),
      { name: 'Peer' },
    );
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, mixed]);
    const places = ['x', 'y', 'z'].flatMap((kind) =>
      [undefined, 'a', 'b'].map((tag): Readonly<Record<string, string>> => ({
        kind,
        ...(tag === undefined ? {} : { tag }),
      })),
    );
    const shown = places.map(
      (context) =>
        new Set(
          a.eligible(a.setPlacement({}, outlet({ context }))!).map((binding) => binding.offer),
        ),
    );
    const entries = entriesOf(a);
    for (const [i, entry] of entries.entries()) {
      const holds = places.map((context) =>
        Object.entries(tests[i]).every(([field, value]) => context[field] === value),
      );
      if (entry.state === 'over') {
        expect(
          shown.some((here) => here.has(entry.offer)),
          `${entry.offer} is called over, and is shown`,
        ).toBe(false);
      } else if (entry.when?.includes('fewer than') !== true) {
        expect(
          places.some((_, p) => holds[p] && !shown[p].has(entry.offer)),
          `${entry.offer} is left out where its condition holds, and the catalogue says nothing of the limit`,
        ).toBe(false);
      }
    }

    // The table is not vacuous: it has offers of each of the three kinds.
    expect(
      entries.map((e) =>
        e.state === 'over' ? 'over' : e.when?.includes('fewer than') === true ? 'some' : 'plain',
      ),
    ).toEqual(['plain', 'plain', 'plain', 'plain', 'some', 'over', 'plain', 'over', 'some']);
    a.dispose();
  });

  it('counts a sidebar by its own limit of eight, in the catalogue and in the placement, so that no view is active that is not shown', async () => {
    const views = Array.from({ length: 10 }, (_, i) => `v${String(i)}`);
    const tools = source(
      'tools',
      [],
      views.map((id) => ({ ...panel, id, label: id, requests: [] })),
      views.map((id) => ({ target: 'owner/side', offer: id })),
      { name: 'Tools' },
    );
    const a = new ExtensionAuthority();
    await a.replaceSources([source('owner', [tabs, side], [], [], { name: 'Owner' }), tools]);
    const placement = a.setPlacement(
      {},
      outlet({ point: 'owner/side', placement: 'sidebar', scopeKey: undefined, context: {} }),
    )!;
    expect(a.eligible(placement)).toHaveLength(8);
    const entries = entriesOf(a, 'owner/side');
    expect(entries.filter((e) => e.state === 'active')).toHaveLength(8);
    expect(entries.filter((e) => e.state === 'over').map((e) => e.offer)).toEqual([
      'tools/v8',
      'tools/v9',
    ]);
    a.dispose();
  });
});

describe('what the authority tells, and whom', () => {
  it('tells a watcher once of each change, whatever read the catalogue in between, and of no time', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    await Promise.resolve();
    const watcher = vi.fn();
    a.subscribeCatalogue(watcher);
    // A change, read at once, as the producer of Problems reads the authority as soon as the records change.
    a.setOrdinaryReady('owner', false);
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'waiting']]);
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledOnce();
    a.setOrdinaryReady('owner', true);
    const first = a.catalogue();
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledTimes(2);
    // A time is nothing in the catalogue: nobody is told and the object is the same.
    const [binding] = a.point(point);
    a.diagnostics.timed(binding, 'render', 12);
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledTimes(2);
    expect(a.catalogue()).toBe(first);
    // A failure is.
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    a.catalogue();
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledTimes(3);
    expect(a.catalogue()).not.toBe(first);
    a.dispose();
  });

  it('is made without evaluating a condition, whatever the placement’s context would say', async () => {
    const a = new ExtensionAuthority();
    const touched = vi.fn();
    const context = new Proxy(
      { kind: 'item' },
      { get: touched, getOwnPropertyDescriptor: touched, ownKeys: touched, has: touched },
    );
    const conditional = source(
      'peer',
      [],
      [offer],
      [{ ...edge, when: [{ field: 'kind', equals: 'item' }] }],
      { name: 'Peer' },
    );
    await a.replaceSources([owner, conditional]);
    const placement = a.setPlacement({}, outlet({ context }))!;
    expect(states(entriesOf(a))).toEqual([['peer/detail', 'active']]);
    expect(touched).not.toHaveBeenCalled();
    a.eligible(placement);
    expect(touched).toHaveBeenCalled();
    a.dispose();
  });

  it('fences every demand of a replaced load even when a listener of the records throws', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const placement = a.setPlacement({}, outlet())!;
    const [binding] = a.point(point);
    const demand = a.beginDemand(placement, binding)!;
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    a.diagnostics.subscribe(() => {
      throw new Error('listener bug');
    });
    await a.replaceSources([owner, { ...peer, generation: 'two' }]);
    expect(demand.signal.aborted).toBe(true);
    expect(a.diagnostics.getSnapshot().records.size).toBe(0);
    a.dispose();
  });
});

describe('what a menu item does', () => {
  const menuPoint = {
    kind: 'menu',
    protocol: 'owner/menu@1',
    fields: {},
    id: 'actions',
    label: 'Actions',
    placement: 'context-menu',
    contract: { ...locator, export: 'actions' },
  } as const satisfies ExtensionPoint;
  const base = { kind: 'menu', protocol: 'owner/menu@1', fields: {}, requests: [] } as const;
  const tool = {
    ...panel,
    id: 'tool',
    label: 'Tool',
    requests: [],
  } as const satisfies ExtensionOffer;
  const offers = [
    { ...base, id: 'about', label: 'About', action: { kind: 'info' } },
    {
      ...base,
      id: 'open',
      label: 'Open',
      action: { kind: 'openView', point: 'owner/side', offer: 'tool' },
    },
    { ...base, id: 'run', label: 'Run', action: { kind: 'command' } },
    {
      ...base,
      id: 'ask',
      label: 'Ask',
      action: { kind: 'command', confirm: { title: 'Ask', body: 'Sure?', verb: 'Ask' } },
    },
    { ...base, id: 'restart', label: 'Restart', action: { kind: 'action', id: 'cache/restart' } },
    {
      ...base,
      id: 'wipe',
      label: 'Wipe',
      action: {
        kind: 'command',
        confirm: { title: 'Wipe', body: 'Gone.', verb: 'Wipe', destructive: true },
      },
    },
    tool,
  ] as const satisfies readonly ExtensionOffer[];
  const ownerOfMenus = source('owner', [menuPoint, side], [], [], { name: 'Owner' });
  const peerOfMenus = source(
    'peer',
    [],
    offers,
    [
      ...offers
        .filter((o) => o.id !== 'tool')
        .map((o) => ({ offer: o.id, target: 'owner/actions' })),
      { offer: 'tool', target: 'owner/side' },
    ],
    { name: 'Peer' },
  );

  it('lists the kind of a menu item, and for a command whether it asks first and whether that question is a destructive one, and nothing of a card or a view', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([ownerOfMenus, peerOfMenus]);
    expect(entriesOf(a, 'owner/actions').map((e) => [e.offer, e.action])).toEqual([
      ['peer/about', { kind: 'info' }],
      ['peer/ask', { kind: 'command', confirm: { destructive: false } }],
      ['peer/open', { kind: 'openView' }],
      ['peer/restart', { kind: 'action' }],
      ['peer/run', { kind: 'command' }],
      ['peer/wipe', { kind: 'command', confirm: { destructive: true } }],
    ]);
    expect(entriesOf(a, 'owner/side').map((e) => [e.offer, 'action' in e])).toEqual([
      ['peer/tool', false],
    ]);
    a.dispose();
  });
});
