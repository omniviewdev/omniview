import { describe, expect, it } from 'vitest';
import { ExtensionAuthority, type CatalogueEntry, type CataloguePoint, type ExtensionCatalogue, type LiveSlot } from './extensionAuthority';
import { setServed } from './servedNeeds';
import { labelOf, labelsOf, type SlotFacts } from './slotLabels';

// What the slot overlay says of a place (EX5b): its point, what kind of place it is, and who fills it or that nobody does.

const slot = (patch: Partial<LiveSlot> = {}): LiveSlot => ({ point: 'owner/tabs', owner: 'owner', ownerName: 'Owner', label: 'Detail tabs', placement: 'detail-tab', placed: true, filledBy: [], ...patch });
const entry = (offer: string, label: string, state: CatalogueEntry['state'] = 'active', when?: string): CatalogueEntry => ({ point: 'owner/actions', offer, label, state, sentence: '', ...(when === undefined ? {} : { when }) });
const menu = (entries: readonly CatalogueEntry[]): CataloguePoint => ({ point: 'owner/actions', owner: 'owner', label: 'Actions', placement: 'context-menu', protocol: 'owner/action@1', fields: [], entries });
const facts = (live: readonly LiveSlot[] = [], points: readonly CataloguePoint[] = []): SlotFacts => ({
  live: new Map(live.map((one) => [one.point, one])),
  catalogue: { points, waiting: [], refusedSources: new Map(), newer: new Map(), notRunning: [] } satisfies ExtensionCatalogue,
  name: (plugin) => plugin.toUpperCase(),
  connection: (plugin, connection) => `${plugin}:${connection}`,
});

describe('what a place says', () => {
  it('says empty for a place nobody fills, and who fills one that is filled, with its offers', () => {
    expect(labelOf('owner/tabs', facts([slot()]))).toEqual({ point: 'owner/tabs', what: 'Detail tab · Detail tabs', fill: 'empty', state: 'empty' });
    expect(labelOf('owner/tabs', facts([slot({ filledBy: [{ offer: 'peer/detail', contributor: 'Peer', label: 'Detail' }, { offer: 'peer/more', contributor: 'Peer', label: 'More' }] })]))).toMatchObject({ fill: 'Peer › Detail, Peer › More', state: 'filled' });
  });

  it('names three and counts the rest', () => {
    const filledBy = ['a', 'b', 'c', 'd', 'e'].map((id) => ({ offer: `p/${id}`, contributor: 'P', label: id }));
    expect(labelOf('owner/tabs', facts([slot({ filledBy })])).fill).toBe('P › a, P › b, P › c +2');
  });

  it('says that a place names a point no running plugin declares, which is what an owner\u2019s author looks for', () => {
    expect(labelOf('owner/gone', facts())).toEqual({ point: 'owner/gone', what: 'Not declared', fill: 'No running plugin declares this point.', state: 'undeclared' });
  });

  it('says who could fill a declared point that no live page placed, by the extensions that are active at it, with the condition of one that has one', () => {
    const declared = menu([entry('peer/note', 'Describe'), entry('peer/gone', 'Gone', 'refused'), entry('other/open', 'Open', 'off'), entry('peer/gated', 'Gated', 'active', 'tags includes on')]);
    expect(labelOf('owner/actions', facts([], [declared]))).toEqual({ point: 'owner/actions', what: 'Menu · Actions', fill: 'PEER › Describe, PEER › Gated (when tags includes on)', state: 'filled' });
    expect(labelOf('owner/actions', facts([], [menu([entry('peer/gone', 'Gone', 'refused')])]))).toMatchObject({ fill: 'empty', state: 'empty' });
  });

  it('prefers what a live placement shows to who could fill the point', () => {
    const declared = menu([entry('peer/note', 'Describe')]);
    expect(labelOf('owner/actions', facts([slot({ point: 'owner/actions', label: 'Actions', placement: 'context-menu' })], [declared]))).toMatchObject({ fill: 'empty', state: 'empty' });
  });

  it('says a menu whose point the page chooses when it opens by the menu points its owner declares, and an owner that declares none as declaring none', () => {
    const second: CataloguePoint = { ...menu([]), point: 'owner/more', label: 'More' };
    expect(labelsOf('owner', facts([], [menu([entry('peer/note', 'Describe')]), second])).map((label) => [label.point, label.fill])).toEqual([['owner/actions', 'PEER › Describe'], ['owner/more', 'empty']]);
    expect(labelsOf('owner', facts([], [{ ...menu([]), placement: 'detail-tab' }]))).toEqual([{ point: 'owner', what: 'Menu', fill: 'OWNER declares no context-menu point.', state: 'undeclared' }]);
    expect(labelsOf('owner/actions', facts([], [menu([])]))).toHaveLength(1);
  });
});

describe('what a place says of an offer that asks what its connection serves', () => {
  const item = { id: 'pulse', label: 'Pulse', kind: 'item', protocol: 'host/status-item@1', requests: [] };
  const manifest = { schemaVersion: 2, id: 'peer', points: [], offers: [item], bindings: [{ offer: 'pulse', target: 'host/status-bar', when: [{ serves: [{ provider: 'acme', type: 'acme:cogs/*' }] }] }] };

  it('waits while the answer is on its way, says who fills it on yes, and that it does not apply on no', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([{ id: 'peer', generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: true }]);
    const holder = {};
    const place = (connection: string) => authority.setPlacement(holder, { point: 'host/status-bar', owner: 'host', placement: 'status-bar', ready: true, visible: true, visit: {}, subject: 'host', context: { plugin: 'owner', connection } });
    const said = () => labelOf('host/status-bar', facts(authority.slots())).fill;
    const answer = (connection: string, types: readonly string[]) => {
      setServed(authority, JSON.stringify(['owner', connection]), { provider: 'acme', types, unread: [] });
    };

    place('c1');
    expect(said()).toBe('Waiting to hear what owner:c1 serves');
    answer('c1', ['acme:cogs/Cog']);
    expect(said()).toBe('peer › Pulse');
    place('c2');
    answer('c2', ['acme:widgets/Widget']);
    expect(said()).toBe('Does not apply here');
    authority.dispose();
  });

  /** A status bar with the offers of `peer`, each bound with its tests, at a resource of `owner`. */
  async function bar(offers: ReadonlyArray<readonly [label: string, when: ReadonlyArray<Record<string, unknown>>]>, facts_: Record<string, string> = { plugin: 'owner', connection: 'c1' }) {
    const authority = new ExtensionAuthority();
    const id = (label: string) => label.toLowerCase();
    await authority.replaceSources([{ id: 'peer', generation: 'one', ordinaryReady: true, manifest: JSON.stringify({ schemaVersion: 2, id: 'peer', points: [],
      offers: offers.map(([label]) => ({ ...item, id: id(label), label })), bindings: offers.map(([label, when]) => ({ offer: id(label), target: 'host/status-bar', when })) }) }]);
    authority.setPlacement({}, { point: 'host/status-bar', owner: 'host', placement: 'status-bar', ready: true, visible: true, visit: {}, subject: 'host', context: facts_ });
    return { authority, said: () => labelOf('host/status-bar', facts(authority.slots())).fill };
  }

  const cogs = { serves: [{ provider: 'acme', type: 'acme:cogs/*' }] };

  it.each([
    ['its type is another', [{ type: [{ provider: 'acme', type: 'acme:cogs/*' }] }], { plugin: 'owner', connection: 'c1', resourceType: 'type:acme/acme:widgets/Widget' }],
    ['the page is at no resource', [{ type: [{ provider: 'acme', type: 'acme:cogs/*' }] }], undefined],
    ['the label is not answered', [{ label: 'app' }], { plugin: 'owner', connection: 'c1', resourceKey: 'one' }],
  ] as const)('says that an offer does not apply when %s', async (_what, when, context) => {
    const { authority, said } = await bar([['Pulse', when]], context);
    expect(said()).toBe('Does not apply here');
    authority.dispose();
  });

  it('says who fills a place where another offer does not apply', async () => {
    const { authority, said } = await bar([['Pulse', [cogs]], ['Gear', [{ type: [{ provider: 'acme', type: 'acme:cogs/*' }] }]]]);
    setServed(authority, JSON.stringify(['owner', 'c1']), { provider: 'acme', types: ['acme:cogs/Cog'], unread: [] });
    expect(said()).toBe('peer › Pulse');
    authority.dispose();
  });

  it('does not wait for a connection on behalf of an offer that another test already rules out', async () => {
    const { authority, said } = await bar([['Pulse', [cogs, { type: [{ provider: 'acme', type: 'acme:cogs/*' }] }]]], { plugin: 'owner', connection: 'c1', resourceType: 'type:acme/acme:widgets/Widget' });
    expect(said()).toBe('Does not apply here');
    authority.dispose();
  });

  it('says that what the connection serves cannot be read, and waits again when it is read again', async () => {
    const { authority, said } = await bar([['Pulse', [cogs]]]);
    setServed(authority, JSON.stringify(['owner', 'c1']), null);
    expect(said()).toBe('Couldn\'t read what owner:c1 serves.');
    setServed(authority, JSON.stringify(['owner', 'c1']), undefined);
    expect(said()).toBe('Waiting to hear what owner:c1 serves');
    authority.dispose();
  });
});
