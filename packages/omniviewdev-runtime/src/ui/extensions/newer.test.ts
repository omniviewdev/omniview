import { describe, expect, it } from 'vitest';
import shared from './newer.cases.json';
import * as rules from './outletTests.js';
import { readExtensionManifest } from './newer.js';
import { decodeExtensionManifest } from './wire.js';

describe('a manifest from a later Omniview, by the cases the host reads too', () => {
  it.each(shared.cases)('$name', ({ manifest, unread, kept }) => {
    const read = readExtensionManifest('acme', JSON.stringify(manifest));
    expect(read.unread).toEqual(unread);
    expect({
      points: read.manifest.points.map((point) => point.id),
      offers: read.manifest.offers.map((offer) => offer.id),
      bindings: read.manifest.bindings.length,
    }).toEqual(kept);
  });

  // The packager's decoder keeps all or refuses, a total as any other part. It reads with the rules of the outlet tests, as the packager does.
  it.each(shared.cases.filter((one) => one.name.includes('over the total')))(
    'is refused by the strict decoder: $name',
    ({ manifest }) => {
      expect(() => decodeExtensionManifest('acme', JSON.stringify(manifest), rules)).toThrow(
        /at most (64 types|32 selections) over all offers and conditions/,
      );
    },
  );

  it.each(shared.refused)('refuses the whole manifest for $name', ({ manifest }) => {
    expect(() => readExtensionManifest('acme', JSON.stringify(manifest))).toThrow(
      /^Extension manifest/,
    );
  });

  // A later version writes into one to three parts at a time. Whatever it writes there takes those parts and what needs them, and nothing else: the host's test draws the same.
  it('leaves out only the parts that a later version wrote into, and what needs them', () => {
    const { seed, rounds, manifest, needs, writes } = shared.generated;
    let state = seed;
    const draw = (below: number): number => (state = (state * 48271) % 2147483647) % below;
    const members = ['points', 'offers', 'bindings', 'root'] as const;
    expect(readExtensionManifest('acme', JSON.stringify(manifest)).unread).toEqual([]);
    for (let round = 0; round < rounds; round++) {
      const written = structuredClone(manifest) as unknown as Record<
        'points' | 'offers' | 'bindings',
        Array<Record<string, unknown>>
      > &
        Record<string, unknown>;
      const touched = new Set<string>();
      const done: string[] = [];
      for (let count = 1 + draw(3); count > 0; count--) {
        const member = members[draw(members.length)]!;
        const write = writes[member][draw(writes[member].length)]!;
        const at = member === 'root' ? 0 : draw(written[member].length);
        const part = member === 'root' ? written : written[member][at]!;
        if (member !== 'root') {
          const before = (
            manifest[member] as ReadonlyArray<{ readonly id?: string; readonly offer?: string }>
          )[at]!;
          touched.add(
            `${member === 'points' ? 'points' : 'offers'}.${(member === 'bindings' ? before.offer : before.id)!}`,
          );
        }
        Object.assign(part, structuredClone(write));
        done.push(`${member}[${at}] ${JSON.stringify(write)}`);
      }
      for (let grown = true; grown;) {
        grown = false;
        for (const [part, on] of Object.entries(needs)) {
          if (!touched.has(part) && on.some((one) => touched.has(one))) {
            touched.add(part);
            grown = true;
          }
        }
      }
      const why = `round ${round}: ${done.join(', ')}`;
      const read = readExtensionManifest('acme', JSON.stringify(written));
      const left = (member: 'points' | 'offers') =>
        manifest[member].map((one) => one.id).filter((id) => !touched.has(`${member}.${id}`));
      expect(
        read.manifest.points.map((one) => one.id),
        why,
      ).toEqual(left('points'));
      expect(
        read.manifest.offers.map((one) => one.id),
        why,
      ).toEqual(left('offers'));
      expect(
        read.manifest.bindings.map((one) => one.offer),
        why,
      ).toEqual(left('offers'));
    }
  });
});
