import { describe, expect, it } from 'vitest';
import shared from './newer.cases.json';
import { readExtensionManifest } from './newer.js';

describe('a manifest from a later Omniview, by the cases the host reads too', () => {
  it.each(shared.cases)('$name', ({ manifest, unread, kept }) => {
    const read = readExtensionManifest('acme', JSON.stringify(manifest));
    expect(read.unread).toEqual(unread);
    expect({ points: read.manifest.points.map(point => point.id), offers: read.manifest.offers.map(offer => offer.id), bindings: read.manifest.bindings.length }).toEqual(kept);
  });

  it.each(shared.refused)('refuses the whole manifest for $name', ({ manifest }) => {
    expect(() => readExtensionManifest('acme', JSON.stringify(manifest))).toThrow(/^Extension manifest/);
  });
});
