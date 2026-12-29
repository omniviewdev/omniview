import {
  HOST_GENERATION,
  HOST_OWNER,
  OFFER_ORDER,
  PLACEMENTS,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ExtensionAuthority,
  type ExtensionOutlet,
  type ExtensionSource,
  type ExtensionSwitches,
} from './extensionAuthority';

// The host is a source of what the window can offer, through the same authority as a plugin: it declares the points the placement catalogue gives it, and an offer of a plugin is admitted there as it is at the point of another plugin. Everything
// here is held to every item point of the host the catalogue has, so that one added to it is covered without a test written for it.

// The items of the host's bars: what the window places of its points today.
const hostEntries = Object.values(PLACEMENTS).filter((entry) => entry.kind === 'item');
type HostEntry = (typeof hostEntries)[number];
const targetOf = (entry: HostEntry) => `${HOST_OWNER}/${entry.hostPoint.id}`;
const ON: ExtensionSwitches = { enabled: true, disabled: new Set() };

type Item = { readonly id: string; readonly hint?: number };
/** A route-less contributor that offers each of its items at the point of an entry, asking for nothing. */
function peerAt(
  entry: HostEntry,
  id: string,
  items: readonly Item[],
  generation = 'one',
): ExtensionSource {
  const offers = items.map(({ id: offer, hint }) => ({
    id: offer,
    label: offer,
    kind: entry.kind,
    protocol: entry.hostPoint.protocol,
    requests: [],
    ...(hint === undefined ? {} : { order: hint }),
  }));
  return {
    id,
    generation,
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers,
      bindings: offers.map(({ id: offer }) => ({ offer, target: targetOf(entry) })),
    }),
  };
}

const outletAt = (entry: HostEntry, patch: Partial<ExtensionOutlet> = {}): ExtensionOutlet => ({
  point: targetOf(entry),
  owner: HOST_OWNER,
  placement: entry.placement,
  ready: true,
  visible: true,
  subject: HOST_OWNER,
  visit: {},
  place: `chrome/${entry.placement}`,
  context: { plugin: 'unit' },
  ...patch,
});
const shown = (a: ExtensionAuthority, token: Parameters<ExtensionAuthority['eligible']>[0]) =>
  a.eligible(token).map((binding) => binding.offer);

afterEach(() => {
  vi.useRealTimers();
});

describe('the host source', () => {
  it('has host points to hold these to', () => {
    expect(hostEntries.length).toBeGreaterThan(0);
  });

  it.each(hostEntries)(
    'declares $placement from the catalogue before any plugin is read, ready by construction, and keeps it through every inventory',
    async (entry) => {
      const a = new ExtensionAuthority();
      const declared = a.declaredPoint(targetOf(entry));
      expect(declared).toMatchObject({
        point: targetOf(entry),
        sourceGeneration: HOST_GENERATION,
        declaration: {
          id: entry.hostPoint.id,
          protocol: entry.hostPoint.protocol,
          kind: entry.kind,
          placement: entry.placement,
        },
      });
      expect(declared?.declaration).not.toHaveProperty('contract');
      expect(a.sourceInfo(HOST_OWNER)).toMatchObject({ generation: HOST_GENERATION, dev: false });
      const point = a.catalogue().points.find((candidate) => candidate.point === targetOf(entry));
      expect(point).toMatchObject({
        owner: HOST_OWNER,
        placement: entry.placement,
        protocol: entry.hostPoint.protocol,
        fields: Object.keys(entry.facts).sort(),
        entries: [],
      });
      expect(point).not.toHaveProperty('read');
      await a.replaceSources([peerAt(entry, 'peer', [{ id: 'cost' }])]);
      await a.replaceSources([]);
      a.clearSources();
      a.retireSource('peer');
      expect(a.declaredPoint(targetOf(entry))).toBe(declared); // Built once for the authority, whatever the inventory is told.
      a.dispose();
    },
  );

  it("is no source of the inventory: a row with the owner of the host is no plugin, and none of the host's points is ever waiting", async () => {
    const [entry] = hostEntries as [HostEntry];
    const a = new ExtensionAuthority();
    await a.replaceSources([
      { id: HOST_OWNER, generation: 'other', ordinaryReady: false, manifest: '{}' },
      peerAt(entry, 'peer', [{ id: 'cost' }]),
    ]);
    expect(a.sourceInfo(HOST_OWNER)?.generation).toBe(HOST_GENERATION);
    expect(a.catalogue().refusedSources.size).toBe(0);
    expect(
      a.catalogue().points.find((candidate) => candidate.point === targetOf(entry))?.entries,
    ).toMatchObject([{ offer: 'peer/cost', state: 'active', sentence: '' }]);
    a.dispose();
  });

  it.each(hostEntries)(
    'admits an item at $placement as active, with the sentence of an offer of any point when it is off, and leaves out a binding that offers its protocol elsewhere',
    async (entry) => {
      const a = new ExtensionAuthority();
      await a.replaceSources([peerAt(entry, 'peer', [{ id: 'cost' }])]);
      const listed = () =>
        a.catalogue().points.find((candidate) => candidate.point === targetOf(entry))!.entries;
      expect(listed()).toMatchObject([
        {
          point: targetOf(entry),
          offer: 'peer/cost',
          label: 'cost',
          state: 'active',
          sentence: '',
        },
      ]);
      a.setSwitches({ enabled: true, disabled: new Set(['peer/cost']) });
      expect(listed()).toMatchObject([
        { offer: 'peer/cost', state: 'off', sentence: 'Turned off on the Extensions page.' },
      ]);
      a.setSwitches({ enabled: false, disabled: new Set() });
      expect(listed()).toMatchObject([
        { state: 'off', sentence: 'All extensions are turned off.' },
      ]);
      expect(a.catalogue().points.some((candidate) => candidate.point === targetOf(entry))).toBe(
        true,
      ); // The point stays declared.
      a.setSwitches(ON);
      const elsewhere = {
        ...peerAt(entry, 'stray', [{ id: 'cost' }]),
        manifest: peerAt(entry, 'stray', [{ id: 'cost' }]).manifest.replace(
          `"target":"${targetOf(entry)}"`,
          '"target":"owner/tabs"',
        ),
      };
      await a.replaceSources([peerAt(entry, 'peer', [{ id: 'cost' }]), elsewhere]);
      expect([...a.catalogue().newer]).toEqual([
        ['stray', 'Left out: offers.cost.targets[0].target'],
      ]);
      a.dispose();
    },
  );

  it.each(hostEntries)(
    'says an item of $placement is over the limit past the window of its contributor, and shows nothing before the switches are told',
    async (entry) => {
      const { edgeWindow } = entry.caps;
      const many = Array.from({ length: edgeWindow + 1 }, (_, i) => ({
        id: `o${String(i).padStart(3, '0')}`,
      }));
      const a = new ExtensionAuthority({ awaitSwitches: true });
      await a.replaceSources([peerAt(entry, 'peer', many)]);
      const token = a.setPlacement({}, outletAt(entry))!;
      expect(a.eligible(token)).toEqual([]); // The window has not been told what is turned off.
      a.setSwitches(ON);
      const entries = a
        .catalogue()
        .points.find((candidate) => candidate.point === targetOf(entry))!.entries;
      // The first offers of a contributor are shown up to its cap, and past its window none is looked at.
      expect(entries.slice(0, entry.caps.contributor).map((candidate) => candidate.state)).toEqual(
        Array.from({ length: entry.caps.contributor }, () => 'active'),
      );
      expect(
        entries
          .filter((candidate) =>
            candidate.sentence.includes(`offers more than ${String(edgeWindow)} there`),
          )
          .map((candidate) => candidate.offer),
      ).toEqual([`peer/${many[edgeWindow].id}`]);
      a.dispose();
    },
  );
});

describe('what a lease of a host point shows', () => {
  it.each(hostEntries)(
    'shows at most the contributor cap of one contributor and the surface cap in all at $placement, and a place ends with its lease',
    async (entry) => {
      const { contributor, surface } = entry.caps;
      const a = new ExtensionAuthority();
      const one = Array.from({ length: contributor + 2 }, (_, i) => ({ id: `o${String(i)}` }));
      const peers = Array.from({ length: surface + 2 }, (_, i) =>
        peerAt(entry, `p${String(i).padStart(2, '0')}`, [{ id: 'x' }]),
      );
      await a.replaceSources([peerAt(entry, 'a-solo', one), ...peers]);
      const token = a.setPlacement({}, outletAt(entry))!;
      const names = shown(a, token);
      expect(names).toHaveLength(surface);
      expect(names.filter((name) => name.startsWith('a-solo/'))).toHaveLength(
        Math.min(contributor, surface),
      );
      expect(a.slots().find((slot) => slot.point === targetOf(entry))).toMatchObject({
        placed: true,
        owner: HOST_OWNER,
      });
      a.endPlacement(token);
      expect(a.eligible(token)).toEqual([]);
      expect(a.slots().find((slot) => slot.point === targetOf(entry))).toBeUndefined();
      a.dispose();
    },
  );

  it.each(hostEntries)(
    'takes the hint before the qualified ID at $placement, and an offer with no hint at the default of the range',
    async (entry) => {
      const a = new ExtensionAuthority();
      const hints = [
        ['p1', 90],
        ['p2', 10],
        ['p3', undefined],
        ['p4', 10],
      ] as const;
      await a.replaceSources(
        hints.map(([id, hint]) =>
          peerAt(entry, id, [{ id: 'x', ...(hint === undefined ? {} : { hint }) }]),
        ),
      );
      const token = a.setPlacement({}, outletAt(entry))!;
      expect(shown(a, token)).toEqual(
        ['p2/x', 'p4/x', 'p3/x', 'p1/x'].slice(0, entry.caps.surface),
      );
      expect(OFFER_ORDER.default).toBe(50);
      // The catalogue lists them in the same order, for no one place.
      expect(
        a
          .catalogue()
          .points.find((candidate) => candidate.point === targetOf(entry))!
          .entries.map((candidate) => candidate.offer),
      ).toEqual(['p2/x', 'p4/x', 'p3/x', 'p1/x']);
      a.dispose();
    },
  );

  it.each(hostEntries)(
    'applies the order and the hiding of a person where the catalogue lets them at $placement, and a hidden item frees its slot and is never a demand',
    async (entry) => {
      expect([entry.orderable, entry.hideable]).toEqual([true, true]);
      const a = new ExtensionAuthority();
      const ids = Array.from(
        { length: entry.caps.surface + 1 },
        (_, i) => `p${String(i).padStart(2, '0')}`,
      );
      await a.replaceSources(ids.map((id) => peerAt(entry, id, [{ id: 'x' }])));
      const token = a.setPlacement({}, outletAt(entry))!;
      const host = ids.map((id) => `${id}/x`);
      expect(shown(a, token)).toEqual(host.slice(0, entry.caps.surface));
      const last = host[host.length - 1];
      a.setArrangement(`chrome/${entry.placement}`, { order: [last], hidden: new Set([host[1]]) });
      expect(shown(a, token)).toEqual(
        [last, host[0], ...host.slice(2, entry.caps.surface)].slice(0, entry.caps.surface),
      );
      const [hidden] = a
        .catalogue()
        .points.find((candidate) => candidate.point === targetOf(entry))!
        .entries.filter((candidate) => candidate.offer === host[1]);
      expect(hidden).toMatchObject({ state: 'active', sentence: '' }); // Hiding is not turning off: the catalogue is made for no one place.
      const binding = a.point(targetOf(entry)).find((candidate) => candidate.offer === host[1])!;
      expect(a.beginDemand(token, binding)).toBeUndefined();
      a.dispose();
    },
  );
});

// A command on an item is chosen at a lease of its own, so the authority is asked for the scope of the choice at a placement that has no scope key: the placement is its scope, and the connection is the one the offer was given.
describe('the command of an item at a host point', () => {
  const carrying = (
    entry: HostEntry,
    id: string,
    action?: Record<string, unknown>,
    requests: readonly string[] = [],
  ): ExtensionSource => {
    const offer = {
      id: 'x',
      label: 'X',
      kind: entry.kind,
      protocol: entry.hostPoint.protocol,
      requests,
      ...(action === undefined ? {} : { action }),
    };
    return {
      id,
      generation: 'one',
      ordinaryReady: false,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id,
        points: [],
        offers: [offer],
        bindings: [{ offer: 'x', target: targetOf(entry) }],
      }),
    };
  };

  const asking = {
    kind: 'command',
    confirm: { title: 'Sweep the cache', body: 'Everything it holds is lost.', verb: 'Sweep' },
  };

  it.each(hostEntries)(
    'says the placement as the scope key and the connection the offer asked for and was given at $placement, and nothing for any item that carries no command',
    async (entry) => {
      expect(entry.scoped).toBe(false);
      const a = new ExtensionAuthority();
      await a.replaceSources([
        carrying(entry, 'asks', asking, ['connection']),
        carrying(entry, 'quiet', { kind: 'command' }),
        carrying(entry, 'told', { kind: 'info' }),
        carrying(entry, 'plain'),
      ]);
      const token = a.setPlacement(
        {},
        outletAt(entry, { context: { plugin: 'unit', connection: 'west' } }),
      )!;
      const demand = (id: string) =>
        a.beginDemand(
          token,
          a.eligible(token).find((binding) => binding.offer === `${id}/x`)!,
        )!;
      expect(a.commandScope(demand('asks'))).toEqual({
        subject: HOST_OWNER,
        scopeKey: entry.placement,
        connection: 'west',
      });
      // It did not ask for the connection of the tab, so it is not told which it is.
      expect(a.commandScope(demand('quiet'))).toEqual({
        subject: HOST_OWNER,
        scopeKey: entry.placement,
      });
      expect(a.commandScope(demand('told'))).toBeUndefined();
      expect(a.commandScope(demand('plain'))).toBeUndefined();
      // A tab with no connection has none to say.
      const bare = a.setPlacement({}, outletAt(entry, { context: {} }))!;
      expect(
        a.commandScope(
          a.beginDemand(
            bare,
            a.eligible(bare).find((binding) => binding.offer === 'asks/x')!,
          )!,
        ),
      ).toEqual({ subject: HOST_OWNER, scopeKey: entry.placement });
      a.dispose();
    },
  );

  it.each(hostEntries)(
    'begins a run for the command of an item at $placement, and for no other item, and the run does not depend on the lease it was chosen at once it has begun',
    async (entry) => {
      const a = new ExtensionAuthority();
      await a.replaceSources([
        carrying(entry, 'runs', { kind: 'command' }),
        carrying(entry, 'told', { kind: 'info' }),
      ]);
      const holder = {};
      const token = a.setPlacement(holder, outletAt(entry))!;
      const demand = (id: string) =>
        a.beginDemand(
          token,
          a.eligible(token).find((binding) => binding.offer === `${id}/x`)!,
        )!;
      expect(a.beginRun(demand('told'))).toBeUndefined();
      const chosen = demand('runs');
      const run = a.beginRun(chosen)!;
      expect(run.signal.aborted).toBe(false);
      expect(a.current(chosen)).toBe(false); // The demand is the choice, and it ends where the run begins.
      a.setPlacement(holder, undefined);
      expect(run.signal.aborted).toBe(false);
      run.end();
      expect(run.signal.aborted).toBe(true);
      a.dispose();
    },
  );
});

describe('what a host point costs', () => {
  it('costs no timer and no subscription for an item, a placement or an arrangement: it is pushed, never polled, and the catalogue is told of none of them', async () => {
    vi.useFakeTimers();
    const entry = hostEntries[0];
    const a = new ExtensionAuthority();
    const told = vi.fn();
    const stop = a.subscribeCatalogue(told);
    await vi.runAllTimersAsync();
    told.mockClear();
    const timers = vi.getTimerCount();
    const peers = Array.from({ length: 100 }, (_, i) =>
      peerAt(entry, `p${String(i).padStart(3, '0')}`, [{ id: 'x' }]),
    );
    await a.replaceSources(peers);
    await Promise.resolve();
    expect(told).toHaveBeenCalledTimes(1); // Once for the whole inventory, which is told once, and not once for an item.
    told.mockClear();
    const token = a.setPlacement({}, outletAt(entry))!;
    a.setArrangement(`chrome/${entry.placement}`, {
      order: ['p099/x'],
      hidden: new Set(['p000/x']),
    });
    a.setArrangement(`chrome/${entry.placement}`, undefined);
    a.endPlacement(token);
    await Promise.resolve();
    expect(told).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(timers);
    expect(vi.getTimerCount()).toBe(0);
    stop();
    a.dispose();
  });
});
