import { describe, expect, it, vi } from 'vitest';
import { readExtensionManifest } from './newer.js';
import type * as Wire from './wire.js';

const asked = vi.hoisted(() => ({ times: 0 }));
vi.mock('./wire.js', async (original) => {
  const real = await original<typeof Wire>();
  return {
    ...real,
    linkedBounds: (manifest: Parameters<typeof real.linkedBounds>[0]) => {
      asked.times += 1;
      real.linkedBounds(manifest);
    },
  };
});

describe('the totals of a manifest from a later Omniview', () => {
  // Each new selection is held to the bounds over all taken before it, so the same types written in another order must be the selection already taken: else a manifest of permutations costs the square of its offers.
  it('holds the same types written in another order to the bounds once', () => {
    const kinds = ['a', 'b', 'c', 'd'];
    const offers = kinds
      .flatMap((first) =>
        kinds
          .filter((second) => second !== first)
          .map((second) => [
            first,
            second,
            ...kinds.filter((rest) => rest !== first && rest !== second),
          ]),
      )
      .map((order, i) => ({
        id: `v${i}`,
        label: 'View',
        kind: 'view',
        protocol: 'acme/rows@1',
        fields: {},
        requests: [],
        linked: { kinds: order },
      }));
    const rows = {
      id: 'rows',
      label: 'Rows',
      kind: 'view',
      protocol: 'acme/rows@1',
      fields: {},
      placement: 'detail-tab',
      contract: { package: '@acme/contract', version: '1.0.0', export: 'rows' },
    };
    const read = readExtensionManifest(
      'acme',
      JSON.stringify({
        schemaVersion: 2,
        id: 'acme',
        later: 1,
        points: [rows],
        offers,
        bindings: offers.map((offer) => ({ offer: offer.id, target: 'acme/rows' })),
      }),
    );
    expect(read.manifest.offers).toHaveLength(offers.length);
    expect(offers.length).toBeGreaterThan(10);
    expect(asked.times).toBe(1);
  });
});
