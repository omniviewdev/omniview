import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  ExtensionAuthority,
  type ExtensionOutlet,
  type ExtensionSource,
} from './extensionAuthority';

// What the authority tells of a plugin from its static manifest (EX5b): what it declares and adds, why it has nothing to say when it has not, what a menu item does, who fills the slots the live pages watch, and the facts of its load.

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
const second = {
  ...definition,
  id: 'more',
  label: 'More',
  requests: ['kind', 'tag'],
} as const satisfies ExtensionOffer;
const edge: ExtensionEdge = { offer: 'detail', target: point };

type Named = Partial<
  Pick<ExtensionSource, 'name' | 'version' | 'ordinaryReady' | 'generation' | 'dev'>
>;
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
const peerMore = (generation: string, version: string) =>
  source(
    'peer',
    [],
    [offer, second],
    [edge, { offer: 'more', target: point, when: [{ field: 'kind', equals: 'item' }] }],
    { name: 'Peer', version, generation },
  );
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

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  vi.restoreAllMocks();
});

describe('what a plugin declares and adds', () => {
  it('lists the points it lets others add to and the offers it adds to others, in the owner’s names, from the manifest alone', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peerMore('one', '0.4.0')]);
    expect(a.extensions('owner')).toEqual({
      version: '2.0.0',
      points: [
        {
          point,
          label: 'Detail tabs',
          placement: 'detail-tab',
          kind: 'view',
          protocol: 'owner/item@1',
          fields: ['kind', 'tag'],
        },
      ],
      offers: [],
    });
    expect(a.extensions('peer')).toEqual({
      version: '0.4.0',
      points: [],
      offers: [
        {
          key: `${point}|peer/detail`,
          offer: 'peer/detail',
          label: 'Detail',
          kind: 'view',
          target: point,
          requests: ['kind'],
          when: '',
          ownerName: 'Owner',
          pointLabel: 'Detail tabs',
        },
        {
          key: `${point}|peer/more`,
          offer: 'peer/more',
          label: 'More',
          kind: 'view',
          target: point,
          requests: ['kind', 'tag'],
          when: 'kind equals item',
          ownerName: 'Owner',
          pointLabel: 'Detail tabs',
        },
      ],
    });
    a.dispose();
  });

  it('names an owner that no running plugin declares by its IDs, and has nothing for a plugin with no source or one whose manifest was refused', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([peer, { ...owner, id: 'broken', manifest: '{"schemaVersion":2}' }]);
    expect(a.extensions('peer')?.offers).toMatchObject([
      { ownerName: 'owner', pointLabel: 'tabs', target: point },
    ]);
    expect(a.extensions('peer')?.offers[0]).not.toHaveProperty('readId');
    expect(a.extensions('broken')).toBeUndefined();
    expect(a.extensions('nobody')).toBeUndefined();
    a.dispose();
  });

  it('is the same object until something in the catalogue changes, so a page can read it as a store', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const first = a.extensions('peer');
    expect(a.extensions('peer')).toBe(first);
    await a.replaceSources([{ ...owner, generation: 'two' }, peer]);
    expect(a.extensions('peer')).not.toBe(first);
    a.dispose();
  });

  it('draws a plugin’s own words, a label, through the host’s text gate', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      source('peer', [], [{ ...offer, label: 'Evil\u202E detail\u001b[31m' }], [edge], {
        name: 'Peer',
      }),
    ]);
    expect(a.extensions('peer')?.offers[0]?.label).toBe('Evil detail');
    a.dispose();
  });
});

describe('why a plugin has nothing to say', () => {
  it('says that its manifest was refused, with the host’s sentence, and that it is installed and not running, and nothing for a plugin that has none or is not known', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      {
        ...source('broken', [], [], [], { name: 'Broken' }),
        error: 'extensions.v2.json could not be read.',
      },
    ]);
    a.setNotRunning([
      {
        id: 'sleepy',
        name: 'Sleepy',
        sentence: 'Not running, so nothing of its extensions is read.',
      },
    ]);
    expect(a.absence('broken')).toBe(
      'Its extension manifest was refused: extensions.v2.json could not be read.',
    );
    expect(a.absence('sleepy')).toBe('Not running, so nothing of its extensions is read.');
    expect(a.absence('owner')).toBeUndefined();
    expect(a.absence('nobody')).toBeUndefined();
    a.dispose();
  });

  it('lists the plugins that are not running in the catalogue, through the host’s text gate, and tells the watchers once of a change and of nothing else', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    await Promise.resolve();
    const told = vi.fn();
    a.subscribeCatalogue(told);
    const sleepy = {
      id: 'sleepy',
      name: 'Sleepy\u202E',
      version: '1.0.0',
      sentence: 'Turned off, so nothing of its extensions is read. Turn it on to read them.',
    };
    a.setNotRunning([sleepy]);
    a.setNotRunning([sleepy]);
    await Promise.resolve();
    expect(told).toHaveBeenCalledOnce();
    expect(a.catalogue().notRunning).toEqual([{ ...sleepy, name: 'Sleepy' }]);
    a.setNotRunning([]);
    await Promise.resolve();
    expect(told).toHaveBeenCalledTimes(2);
    expect(a.catalogue().notRunning).toEqual([]);
    a.dispose();
  });

  it('says in the catalogue what decides whether an offer applies, and nothing for one that applies wherever its point is placed', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peerMore('one', '0.4.0')]);
    const [detail, more] = a.catalogue().points.find((point) => point.owner !== 'host')!.entries;
    expect(detail).not.toHaveProperty('when');
    expect(more).toMatchObject({ offer: 'peer/more', state: 'active', when: 'kind equals item' });
    a.dispose();
  });
});

describe('what a menu item does', () => {
  const menu = {
    kind: 'menu',
    protocol: 'owner/actions@1',
    fields: { tag: 'string' },
    optional: ['tag'],
  } as const;
  const actions = {
    ...menu,
    id: 'actions',
    label: 'Actions',
    placement: 'context-menu',
    contract: { ...locator, export: 'actions' },
  } as const satisfies ExtensionPoint;
  const offers = [
    { ...menu, id: 'note', label: 'Note', requests: ['tag'], action: { kind: 'info' } },
    { ...menu, id: 'sync', label: 'Sync', requests: [], action: { kind: 'command' } },
    {
      ...menu,
      id: 'ask',
      label: 'Ask',
      requests: [],
      action: { kind: 'command', confirm: { title: 'Sync?', body: 'Sync now.', verb: 'Sync' } },
    },
    {
      ...menu,
      id: 'wipe',
      label: 'Wipe',
      requests: [],
      action: {
        kind: 'command',
        confirm: {
          title: 'Wipe it?',
          body: 'It cannot be undone.',
          verb: 'Wipe',
          destructive: true,
        },
      },
    },
  ] as const satisfies readonly ExtensionOffer[];

  it('says whether an offer shows information or runs a command, and for a command whether it asks first and whether that question is destructive, in the catalogue and in what the plugin declares', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source('owner', [actions], [], [], { name: 'Owner' }),
      source(
        'peer',
        [],
        offers,
        offers.map((each) => ({ offer: each.id, target: 'owner/actions' })),
        { name: 'Peer' },
      ),
    ]);
    const wanted = {
      'peer/note': { kind: 'info' },
      'peer/sync': { kind: 'command' },
      'peer/ask': { kind: 'command', confirm: { destructive: false } },
      'peer/wipe': { kind: 'command', confirm: { destructive: true } },
    };
    const catalogued = Object.fromEntries(
      a
        .catalogue()
        .points.find((point) => point.owner !== 'host')!
        .entries.map((entry) => [entry.offer, entry.action]),
    );
    const declared = Object.fromEntries(
      a.extensions('peer')!.offers.map((one) => [one.offer, one.action]),
    );
    expect(catalogued).toEqual(wanted);
    expect(declared).toEqual(wanted);
    a.dispose();
  });
});

describe('the slots the live pages watch', () => {
  it('lists a point a page watches with nobody in it, and the contributors of a point that is placed, in host order', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      owner,
      source('aaa', [], [{ ...offer, label: 'First' }], [edge], { name: 'Aaa' }),
      peer,
    ]);
    const stop = a.subscribePoint(point, () => undefined);
    expect(a.slots()).toEqual([
      {
        point,
        owner: 'owner',
        ownerName: 'Owner',
        label: 'Detail tabs',
        placement: 'detail-tab',
        placed: false,
        filledBy: [],
      },
    ]);
    const holder = {};
    const placement = a.setPlacement(holder, outlet())!;
    expect(a.slots()).toEqual([
      {
        point,
        owner: 'owner',
        ownerName: 'Owner',
        label: 'Detail tabs',
        placement: 'detail-tab',
        placed: true,
        filledBy: [
          { offer: 'aaa/detail', contributor: 'Aaa', label: 'First' },
          { offer: 'peer/detail', contributor: 'Peer', label: 'Detail' },
        ],
      },
    ]);
    a.endPlacement(placement);
    expect(a.slots()[0]).toMatchObject({ placed: false, filledBy: [] });
    stop();
    expect(a.slots()).toEqual([]);
    a.dispose();
  });

  it('lists only what the placement shows: an offer whose condition does not hold for the owner’s facts does not fill it', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peerMore('one', '0.4.0')]);
    const holder = {};
    a.setPlacement(holder, outlet({ context: { kind: 'other' } }));
    expect(a.slots()[0]?.filledBy.map((f) => f.offer)).toEqual(['peer/detail']);
    a.setPlacement(holder, outlet({ context: { kind: 'item' } }));
    expect(a.slots()[0]?.filledBy.map((f) => f.offer)).toEqual(['peer/detail', 'peer/more']);
    a.dispose();
  });

  it('leaves out a point that no running plugin declares', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([peer]);
    a.subscribePoint(point, () => undefined);
    expect(a.slots()).toEqual([]);
    a.dispose();
  });

  it('tells a watcher once, in a microtask, of a page that watches, places or lets go, and nobody asks for a thing when there is none', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    const microtask = vi.spyOn(globalThis, 'queueMicrotask');
    const stop = a.subscribePoint(point, () => undefined);
    const placement = a.setPlacement({}, outlet())!;
    a.endPlacement(placement);
    stop();
    expect(microtask).not.toHaveBeenCalled();
    const told = vi.fn();
    const stopWatching = a.subscribeSlots(told);
    const again = a.subscribePoint(point, () => undefined);
    a.setPlacement({}, outlet());
    await Promise.resolve();
    expect(told).toHaveBeenCalledOnce();
    again();
    await Promise.resolve();
    expect(told).toHaveBeenCalledTimes(2);
    stopWatching();
    a.subscribePoint(point, () => undefined);
    await Promise.resolve();
    expect(told).toHaveBeenCalledTimes(2);
    a.dispose();
  });
});

describe('the facts of a load', () => {
  it('says the generation and whether a dev server serves the plugin, and the name and version as the sentences say them', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      { ...owner, generation: 'g-owner' },
      { ...peer, generation: 'g-peer', dev: true },
    ]);
    expect(a.sourceInfo('owner')).toEqual({
      name: 'Owner',
      version: '2.0.0',
      generation: 'g-owner',
      dev: false,
    });
    expect(a.sourceInfo('peer')).toEqual({
      name: 'Peer',
      version: '0.4.0',
      generation: 'g-peer',
      dev: true,
    });
    expect(a.sourceInfo('nobody')).toBeUndefined();
    a.dispose();
  });

  it('says that the host started with every extension off, tells the watchers of it and of nothing else', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([owner, peer]);
    await Promise.resolve();
    const told = vi.fn();
    a.subscribeCatalogue(told);
    expect(a.startupOverride()).toBe(false);
    a.setStartupOverride(true);
    a.setStartupOverride(true);
    await Promise.resolve();
    expect(a.startupOverride()).toBe(true);
    expect(told).toHaveBeenCalledOnce();
    a.setStartupOverride(false);
    await Promise.resolve();
    expect(told).toHaveBeenCalledTimes(2);
    a.dispose();
  });
});
