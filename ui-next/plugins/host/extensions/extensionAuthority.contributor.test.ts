import type {
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it } from 'vitest';
import {
  ExtensionAuthority,
  type ExtensionBinding,
  type ExtensionSource,
} from './extensionAuthority';

// What the authority tells a contributor's own code of the load it runs for (A29, EX9): a signal that ends when the window withdraws that load, and whether the plugin has a process.
const point = 'owner/tabs';
const tabs = {
  protocol: 'owner/item@1',
  kind: 'view',
  fields: { kind: 'string' },
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail',
  contract: { package: '@unit/points', version: '1.0.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const detail = {
  protocol: 'owner/item@1',
  kind: 'view',
  fields: { kind: 'string' },
  id: 'detail',
  label: 'Detail',
  requests: ['kind'],
} as const satisfies ExtensionOffer;

function source(
  id: string,
  generation: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  extra: Partial<ExtensionSource> = {},
): ExtensionSource {
  const manifest: ExtensionManifest = {
    schemaVersion: 2,
    id,
    points,
    offers,
    bindings: offers.map((each) => ({ offer: each.id, target: point })),
  };
  return {
    id,
    generation,
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    ...extra,
  };
}

const owner = source('owner', 'owner-1', [tabs], []);
const peer = (generation = 'peer-1', extra: Partial<ExtensionSource> = {}): ExtensionSource =>
  source('peer', generation, [], [detail], extra);

async function admitted(contributor: ExtensionSource = peer()) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, contributor]);
  const binding: ExtensionBinding = authority.point(point)[0];
  return { authority, binding, load: authority.contributorOf(binding)! };
}

describe('the load of a contributor, as its own code sees it', () => {
  it('is one signal for each load of the contributor, with what the inventory said of its process', async () => {
    const { authority, binding, load } = await admitted(peer('peer-1', { backend: false }));
    expect(load.signal.aborted).toBe(false);
    expect(load.backend).toBe(false);
    expect(authority.contributorOf(binding)?.signal).toBe(load.signal);
    expect((await admitted()).load.backend).toBeUndefined();
    expect((await admitted(peer('peer-1', { backend: true }))).load.backend).toBe(true);
  });

  it.each([
    [
      'a reload or an update: another generation',
      async (a: ExtensionAuthority) => a.replaceSources([owner, peer('peer-2')]),
    ],
    [
      'an uninstall or a stop: the plugin is no longer running',
      async (a: ExtensionAuthority) => a.replaceSources([owner]),
    ],
    [
      'other bytes under the same generation',
      async (a: ExtensionAuthority) =>
        a.replaceSources([
          owner,
          { ...peer(), manifest: peer().manifest.replace('Detail', 'Other') },
        ]),
    ],
    [
      'the host retiring the plugin',
      async (a: ExtensionAuthority) => {
        a.retireSource('peer');
        await Promise.resolve();
      },
    ],
    [
      'the host retiring every plugin',
      async (a: ExtensionAuthority) => {
        a.clearSources();
        await Promise.resolve();
      },
    ],
    [
      'the window going',
      async (a: ExtensionAuthority) => {
        a.dispose();
        await Promise.resolve();
      },
    ],
  ])('ends with the load when it is withdrawn by %s', async (_how, withdraw) => {
    const { authority, binding, load } = await admitted();
    expect(authority.contributorOf(binding)).toBeDefined();
    await withdraw(authority);
    expect(load.signal.aborted).toBe(true);
    expect(authority.contributorOf(binding)).toBeUndefined();
  });

  it('is not the next load’s: a binding of the old generation has no load, and the new generation has a signal of its own', async () => {
    const { authority, binding, load } = await admitted();
    await authority.replaceSources([owner, peer('peer-2')]);
    const next = authority.point(point)[0];
    expect(authority.contributorOf(binding)).toBeUndefined();
    expect(authority.contributorOf(next)?.signal).not.toBe(load.signal);
    expect(authority.contributorOf(next)?.signal.aborted).toBe(false);
  });

  it('is left alone by the contributor’s owner going: the contributor’s load goes on, and what is bound to the owner’s point is withdrawn', async () => {
    const { authority, binding, load } = await admitted();
    await authority.replaceSources([peer()]);
    expect(authority.point(point)).toEqual([]);
    expect(load.signal.aborted).toBe(false);
    expect(authority.contributorOf(binding)?.signal).toBe(load.signal);
  });

  it('ends after every demand bound to the load is fenced, so that nothing it stops can see a demand that is still live', async () => {
    const { authority, binding, load } = await admitted();
    const placement = authority.setPlacement(
      {},
      {
        point,
        owner: 'owner',
        placement: 'detail-tab',
        ready: true,
        visible: true,
        subject: 'item',
        connection: 'west',
        visit: {},
        scopeKey: 'first',
        context: { kind: 'item' },
      },
    )!;
    const demand = authority.beginDemand(placement, binding)!;
    const seen: string[] = [];
    demand.signal.addEventListener('abort', () =>
      seen.push(`demand ${String(authority.current(demand))}`),
    );
    load.signal.addEventListener('abort', () =>
      seen.push(`load ${String(authority.current(demand))}`),
    );
    await authority.replaceSources([owner, peer('peer-2')]);
    expect(seen).toEqual(['demand false', 'load false']);
  });

  it('counts what the contributor asked of its runtime for each load of it: the page reads it by plugin, a new load starts at none, and a failure is counted for the load that the binding was issued from', async () => {
    const { authority, binding, load } = await admitted();
    expect(authority.backendCalls('peer')).toBe(load.calls);
    expect(authority.backendCalls('peer')).toEqual({ calls: 0, failed: 0 });
    load.calls.calls = 3;
    await authority.replaceSources([owner, peer('peer-2')]);
    const next = authority.point(point)[0];
    expect(authority.backendCalls('peer')).toEqual({ calls: 0, failed: 0 });
    expect(authority.backendCalls('peer')).not.toBe(load.calls);
    expect(authority.contributorOf(next)?.calls).toBe(authority.backendCalls('peer'));
    authority.countFailure(binding);
    expect(authority.backendCalls('peer')).toEqual({ calls: 0, failed: 0 });
    authority.countFailure(next);
    expect(authority.backendCalls('peer')).toEqual({ calls: 0, failed: 1 });
    expect(authority.backendCalls('nobody')).toBeUndefined();
  });
});
