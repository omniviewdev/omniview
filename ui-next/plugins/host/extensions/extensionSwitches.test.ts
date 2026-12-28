import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it, vi } from 'vitest';
import {
  ExtensionAuthority,
  type CatalogueEntry,
  type ExtensionOutlet,
  type ExtensionSource,
  type ExtensionSwitches,
} from './extensionAuthority';

// What a person turns off, in Settings and on the Extensions page (EX5a): one offer, or every offer. The authority takes the switches as it takes a source: it withdraws what they turn off as a retired generation's contributions are withdrawn, and a contribution turned
// on again is drawn without a reload. A switch asks nobody anything; nothing is off until it is told.

const point = 'owner/tabs';
const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: locator,
} as const satisfies ExtensionPoint;
const offer = (id: string, label = id): ExtensionOffer => ({
  ...definition,
  id,
  label,
  requests: ['kind'],
});
const edge = (id: string): ExtensionEdge => ({ offer: id, target: point });

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  name: string,
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: 'one',
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    name,
  };
}

const owner = source('owner', [tabs], [], [], 'Owner');
const peer = source(
  'peer',
  [],
  [offer('detail', 'Detail'), offer('more', 'More')],
  [edge('detail'), edge('more')],
  'Peer',
);
const sibling = source('sibling', [], [offer('detail', 'Other')], [edge('detail')], 'Sibling');
// Built against a definition with one field more than the owner's: the same protocol ID, another definition.
const incompatible = source(
  'older',
  [],
  [
    {
      ...definition,
      id: 'stale',
      label: 'Stale',
      requests: ['kind'],
      fields: { kind: 'string', tag: 'string' },
    },
  ],
  [edge('stale')],
  'Older',
);

const ON: ExtensionSwitches = { enabled: true, disabled: new Set() };
const off = (...offers: readonly string[]): ExtensionSwitches => ({
  enabled: true,
  disabled: new Set(offers),
});
const ALL_OFF: ExtensionSwitches = { enabled: false, disabled: new Set() };

const outlet = (patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet => ({
  point,
  owner: 'owner',
  placement: 'detail-tab',
  ready: true,
  visible: true,
  subject: 'item',
  connection: 'west',
  visit: {},
  scopeKey: 'first-incarnation',
  context: { kind: 'item' },
  ...patch,
});
const offersOf = (a: ExtensionAuthority): readonly string[] =>
  a.point(point).map((binding) => binding.offer);
const entriesOf = (a: ExtensionAuthority): readonly CatalogueEntry[] =>
  a.catalogue().points.find((candidate) => candidate.point === point)?.entries ?? [];
const states = (entries: readonly CatalogueEntry[]) =>
  entries.map((entry) => [entry.offer, entry.state]);

// Sections stay live together, where a placement keeps one view and one foreground demand and the next choice displaces the one before it: the demands of these are what a switch has to cancel, and nothing else has cancelled them already.
const facts = {
  kind: 'section',
  protocol: 'owner/cards@1',
  fields: { used: 'number', capacity: 'number' },
  schema: { label: 'string', value: 'string' },
} as const;
const cards = {
  ...facts,
  id: 'cards',
  placement: 'overview-section',
  label: 'Cards',
  contract: { ...locator, export: 'cards' },
} as const satisfies ExtensionPoint;
const card = (id: string): ExtensionOffer => ({
  ...facts,
  id,
  label: id,
  requests: ['used', 'capacity'],
});
const cardEdge = (id: string): ExtensionEdge => ({ offer: id, target: 'owner/cards' });
const cardsOwner = source('owner', [tabs, cards], [], [], 'Owner');
const cardsPeer = source(
  'peer',
  [],
  [card('one'), card('two')],
  [cardEdge('one'), cardEdge('two')],
  'Peer',
);
const cardsSibling = source('sibling', [], [card('one')], [cardEdge('one')], 'Sibling');

/** The three demands at the owner's cards, live together: each is asserted live before a test turns a switch. */
async function liveCards() {
  const a = new ExtensionAuthority();
  await a.replaceSources([cardsOwner, cardsPeer, cardsSibling]);
  const placement = a.setPlacement(
    {},
    outlet({
      point: 'owner/cards',
      placement: 'overview-section',
      context: { used: 1, capacity: 3 },
    }),
  )!;
  const bindings = a.point('owner/cards');
  const demands = bindings.map((binding) => a.beginDemand(placement, binding)!);
  expect(bindings.map((binding) => binding.offer)).toEqual(['peer/one', 'peer/two', 'sibling/one']);
  expect(demands.map((demand) => demand.signal.aborted)).toEqual([false, false, false]);
  return { a, placement, bindings, demands };
}

async function admitted(...sources: readonly ExtensionSource[]) {
  const a = new ExtensionAuthority();
  await a.replaceSources([owner, peer, sibling, ...sources]);
  return a;
}

describe('an offer that a person turned off', () => {
  it('aborts the demand of an offer that is turned off', async () => {
    const { a, demands } = await liveCards();
    a.setSwitches(off('peer/two'));
    expect(demands[1].signal.aborted).toBe(true);
    expect(a.current(demands[1])).toBe(false);
    a.dispose();
  });

  it('leaves the demands, the rows and the watchers of its siblings as they were', async () => {
    const { a, placement, bindings, demands } = await liveCards();
    const told = vi.fn();
    a.subscribePoint('owner/cards', told);
    a.setSwitches(off('peer/two'));
    expect(
      [demands[0], demands[2]].map((demand) => [demand.signal.aborted, a.current(demand)]),
    ).toEqual([
      [false, true],
      [false, true],
    ]);
    expect(a.point('owner/cards')).toHaveLength(2);
    expect(a.point('owner/cards')[0]).toBe(bindings[0]);
    expect(a.point('owner/cards')[1]).toBe(bindings[2]);
    expect(a.eligible(placement)).toEqual([bindings[0], bindings[2]]);
    expect(told).toHaveBeenCalledOnce();
    a.dispose();
  });

  it('is drawn again when it is turned on, as it would be after an install: a new binding at the same placement, with nothing reloaded', async () => {
    const a = await admitted();
    const placement = a.setPlacement({}, outlet())!;
    const [, more] = a.point(point);
    a.setSwitches(off('peer/more'));
    a.setSwitches(ON);
    const back = a.point(point);
    expect(back.map((binding) => binding.offer)).toEqual([
      'peer/detail',
      'peer/more',
      'sibling/detail',
    ]);
    expect(back[1]).not.toBe(more);
    expect(a.eligible(placement)).toEqual(back);
    expect(a.beginDemand(placement, back[1])?.signal.aborted).toBe(false);
    a.dispose();
  });

  it('takes no place of its contributor\u2019s window, so that turning one off lets another that was never looked at in', async () => {
    const ids = Array.from({ length: 33 }, (_, i) => `x${String(i).padStart(2, '0')}`);
    const crowd = source(
      'crowd',
      [],
      ids.map((id) => offer(id)),
      ids.map(edge),
      'Crowd',
    );
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, crowd]);
    expect(entriesOf(a).at(-1)).toMatchObject({
      offer: 'crowd/x32',
      state: 'over',
      sentence: expect.stringContaining('only the first 32 count') as string,
    });
    a.setSwitches(off('crowd/x00'));
    expect(entriesOf(a)[0]).toMatchObject({ offer: 'crowd/x00', state: 'off' });
    expect(entriesOf(a).at(-1)).toMatchObject({
      offer: 'crowd/x32',
      state: 'over',
      sentence: expect.stringContaining('at most 3 of its offers') as string,
    });
    a.dispose();
  });

  it('is said to be off by the catalogue, in its place among the others, with the sentence that says who turned it off', async () => {
    const a = await admitted();
    expect(states(entriesOf(a))).toEqual([
      ['peer/detail', 'active'],
      ['peer/more', 'active'],
      ['sibling/detail', 'active'],
    ]);
    a.setSwitches(off('peer/more', 'unknown/ghost'));
    expect(entriesOf(a).map((entry) => [entry.offer, entry.state, entry.sentence])).toEqual([
      ['peer/detail', 'active', ''],
      ['peer/more', 'off', 'Turned off on the Extensions page.'],
      ['sibling/detail', 'active', ''],
    ]);
    a.setSwitches(ON);
    expect(states(entriesOf(a))).toEqual([
      ['peer/detail', 'active'],
      ['peer/more', 'active'],
      ['sibling/detail', 'active'],
    ]);
    a.dispose();
  });

  it('is off before anything else is said of it: not refused, and not a problem, though it was built for another definition', async () => {
    const a = await admitted(incompatible);
    expect(entriesOf(a).find((entry) => entry.offer === 'older/stale')).toMatchObject({
      state: 'refused',
    });
    expect(a.refusals().refusedOffers.map((entry) => entry.offer)).toEqual(['older/stale']);
    a.setSwitches(off('older/stale'));
    expect(entriesOf(a).find((entry) => entry.offer === 'older/stale')).toMatchObject({
      state: 'off',
      sentence: 'Turned off on the Extensions page.',
    });
    expect(a.refusals().refusedOffers).toEqual([]);
    a.setSwitches(ON);
    expect(a.refusals().refusedOffers.map((entry) => entry.offer)).toEqual(['older/stale']);
    a.dispose();
  });

  it('is off while it waits for an owner nobody runs, and is listed so that it can be turned on', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([peer]);
    expect(a.catalogue().waiting.map((entry) => [entry.offer, entry.state])).toEqual([
      ['peer/detail', 'waiting'],
      ['peer/more', 'waiting'],
    ]);
    a.setSwitches(off('peer/more'));
    expect(a.catalogue().waiting.map((entry) => [entry.offer, entry.state])).toEqual([
      ['peer/detail', 'waiting'],
      ['peer/more', 'off'],
    ]);
    a.dispose();
  });

  it('is off from the first draw when the switches are told before the sources arrive, which is how a window starts', async () => {
    const a = new ExtensionAuthority();
    a.setSwitches(off('peer/more'));
    await a.replaceSources([owner, peer, sibling]);
    expect(offersOf(a)).toEqual(['peer/detail', 'sibling/detail']);
    expect(states(entriesOf(a))).toEqual([
      ['peer/detail', 'active'],
      ['peer/more', 'off'],
      ['sibling/detail', 'active'],
    ]);
    a.dispose();
  });

  it('leaves a terminal\u2019s owner with no menu binding while its only menu offer is off, so that no adapter is run to look for one', async () => {
    const actions = {
      protocol: 'owner/actions@1',
      kind: 'menu',
      fields: {},
      id: 'actions',
      placement: 'context-menu',
      label: 'Actions',
      contract: { ...locator, export: 'actions' },
    } as const satisfies ExtensionPoint;
    const note: ExtensionOffer = {
      protocol: 'owner/actions@1',
      kind: 'menu',
      fields: {},
      id: 'note',
      label: 'Note',
      requests: [],
      action: { kind: 'info' },
    };
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('owner', [tabs, actions], [], [], 'Owner'),
      source('noter', [], [note], [{ offer: 'note', target: 'owner/actions' }], 'Noter'),
    ]);
    expect(a.hasMenuBindings('owner', 'one')).toBe(true);
    a.setSwitches(off('noter/note'));
    expect(a.hasMenuBindings('owner', 'one')).toBe(false);
    a.setSwitches(ON);
    expect(a.hasMenuBindings('owner', 'one')).toBe(true);
    a.setSwitches(ALL_OFF);
    expect(a.hasMenuBindings('owner', 'one')).toBe(false);
    a.dispose();
  });
});

describe('every extension turned off', () => {
  it('empties every point, and keeps the sources, the declared points and the owner\u2019s placements, so that turning it on needs no reload', async () => {
    const a = await admitted();
    const placement = a.setPlacement({}, outlet())!;
    a.setSwitches(ALL_OFF);
    expect(a.point(point)).toEqual([]);
    expect(a.eligible(placement)).toEqual([]);
    expect(a.declaredPoint(point)?.sourceGeneration).toBe('one');
    expect(a.catalogue().points.map((candidate) => candidate.point)).toEqual([
      'host/connection-panel',
      'host/list-column',
      'host/resource-item',
      'host/resource-panel',
      'host/resource-section',
      'host/resource-tab',
      'host/status-bar',
      'host/top-bar',
      point,
    ]); // The host's own points stay declared, as the owner's do.
    a.setSwitches(ON);
    expect(offersOf(a)).toEqual(['peer/detail', 'peer/more', 'sibling/detail']);
    expect(a.eligible(placement)).toHaveLength(3);
    a.dispose();
  });

  it('aborts every live demand', async () => {
    const { a, demands } = await liveCards();
    a.setSwitches(ALL_OFF);
    expect(demands.map((demand) => demand.signal.aborted)).toEqual([true, true, true]);
    a.dispose();
  });

  it('says every offer is off by the one switch, even one that was turned off on its own: no offer is a problem then, though a plugin whose manifest was refused still is', async () => {
    const a = new ExtensionAuthority();
    const unreadable: ExtensionSource = {
      id: 'unreadable',
      generation: 'one',
      manifest: '',
      ordinaryReady: false,
      error: 'extensions.v2.json could not be read.',
    };
    await a.replaceSources([owner, peer, sibling, incompatible, unreadable]);
    a.setSwitches({ enabled: false, disabled: new Set(['peer/more']) });
    expect(entriesOf(a).map((entry) => [entry.offer, entry.state, entry.sentence])).toEqual([
      ['older/stale', 'off', 'All extensions are turned off.'],
      ['peer/detail', 'off', 'All extensions are turned off.'],
      ['peer/more', 'off', 'All extensions are turned off.'],
      ['sibling/detail', 'off', 'All extensions are turned off.'],
    ]);
    expect(a.refusals().refusedOffers).toEqual([]);
    expect([...a.refusals().refusedSources.keys()]).toEqual(['unreadable']);
    a.setSwitches(off('peer/more'));
    expect(entriesOf(a).find((entry) => entry.offer === 'peer/more')?.sentence).toBe(
      'Turned off on the Extensions page.',
    );
    a.dispose();
  });
});

describe('the switches', () => {
  it('tell a watcher of the catalogue once of a change, and nobody of a change to what is already so', async () => {
    const a = await admitted();
    await Promise.resolve();
    const watcher = vi.fn();
    a.subscribeCatalogue(watcher);
    const told = vi.fn();
    a.subscribePoint(point, told);
    const first = a.catalogue();
    a.setSwitches(off('peer/more'));
    expect(a.catalogue()).not.toBe(first);
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledOnce();
    a.setSwitches(off('peer/more'));
    a.setSwitches({ enabled: true, disabled: new Set(['peer/more']) });
    const second = a.catalogue();
    await Promise.resolve();
    expect(watcher).toHaveBeenCalledOnce();
    expect(told).toHaveBeenCalledOnce();
    expect(a.catalogue()).toBe(second);
    a.dispose();
  });
});

describe('an authority that waits for the switches', () => {
  it('places nothing until it is told what is off, however many plugins it has, and then places only what is not, even when it is told that nothing is', async () => {
    const a = new ExtensionAuthority({ awaitSwitches: true });
    await a.replaceSources([owner, peer, sibling]);
    const placement = a.setPlacement({}, outlet())!;
    expect(offersOf(a)).toEqual([]);
    expect(a.eligible(placement)).toEqual([]);
    a.setSwitches(off('peer/more'));
    expect(offersOf(a)).toEqual(['peer/detail', 'sibling/detail']);
    expect(a.eligible(placement)).toHaveLength(2);
    a.dispose();

    const b = new ExtensionAuthority({ awaitSwitches: true });
    await b.replaceSources([owner, peer]);
    expect(offersOf(b)).toEqual([]);
    b.setSwitches(ON);
    expect(offersOf(b)).toEqual(['peer/detail', 'peer/more']);
    b.dispose();
  });
});
