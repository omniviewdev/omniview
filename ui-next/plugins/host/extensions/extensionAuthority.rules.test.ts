import type * as ExtensionsV2 from '@omniviewdev/runtime/internal/extensions-v2';
import type {
  ExtensionManifest,
  ExtensionOffer,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it, vi } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';

const load = vi.hoisted(() => ({ calls: 0, fails: true }));
vi.mock('@omniviewdev/runtime/internal/extensions-v2', async (original) => {
  const real = await original<typeof ExtensionsV2>();
  return {
    ...real,
    loadNewer: async () => {
      load.calls += 1;
      return load.fails ? Promise.reject(new Error('the chunk did not come')) : real.loadNewer();
    },
  };
});

const item = {
  id: 'pulse',
  label: 'Pulse',
  kind: 'item',
  protocol: 'host/status-item@1',
  requests: [],
} as const satisfies ExtensionOffer;

function source(id: string, when?: ReadonlyArray<Record<string, unknown>>): ExtensionSource {
  const manifest = {
    schemaVersion: 2,
    id,
    points: [],
    offers: [item],
    bindings: [{ offer: 'pulse', target: 'host/status-bar', ...(when ? { when } : {}) }],
  } as unknown as ExtensionManifest;
  return { id, generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: true };
}

const offered = (a: ExtensionAuthority) =>
  a
    .catalogue()
    .points.find((one) => one.point === 'host/status-bar')
    ?.entries.map((entry) => entry.offer) ?? [];

describe('the rules of the tests of an outlet, when their chunk does not load', () => {
  it("keeps back only the plugins that need them, says so in the host's words, and asks again at the next inventory read", async () => {
    const rows = [
      source('plain'),
      source('tested', [{ serves: [{ provider: 'acme', type: '*' }] }]),
    ];
    const a = new ExtensionAuthority();
    await a.replaceSources(rows);
    expect(offered(a)).toEqual(['plain/pulse']);
    expect([...a.refusals().refusedSources]).toEqual([
      ['tested', 'Not read yet. Omniview will try again.'],
    ]);
    expect(load.calls).toBe(1);

    load.fails = false;
    await a.replaceSources(rows);
    expect(offered(a)).toEqual(['plain/pulse', 'tested/pulse']);
    expect([...a.refusals().refusedSources]).toEqual([]);
    expect(load.calls).toBe(2);
  });
});
