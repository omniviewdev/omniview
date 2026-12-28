import { THEME_FAMILY_CONTRACT } from '@omniviewdev/kit/theme';
import { describe, expect, it } from 'vitest';
import {
  facetValues,
  hasNewerPublication,
  listEntry,
  recommendedRelease,
  releaseVerb,
} from './catalog';
import { createPluginsModel } from './model';
import { catalogEntry, harness, inventoryEntry, publishedRelease } from './testing';

function installedVersion(version: string) {
  const seed = [inventoryEntry('alpha', { metadata: { version } })];
  return createPluginsModel(harness(seed, { seed: () => seed }).deps).row('alpha');
}

it('lists only current-contract themes as supported in the registry', () => {
  const entry = (contracts: readonly number[]) =>
    listEntry(
      'palette',
      undefined,
      catalogEntry('palette', {
        theme_summary: { contracts, schemes: ['dark'], high_contrast: false },
      }),
      'registry',
    );
  expect(facetValues(entry([THEME_FAMILY_CONTRACT]), 'registry', 'themeContract')).toEqual([
    'Supported by this version',
  ]);
  expect(facetValues(entry([2]), 'registry', 'themeContract')).toEqual([
    'Not supported by this version',
  ]);
  expect(facetValues(entry([THEME_FAMILY_CONTRACT, 2]), 'registry', 'themeContract')).toEqual([
    'Not supported by this version',
  ]);
});

describe('choosing a published release', () => {
  it('prefers a compatible release on the effective feature channel, then falls back to a supported stable package', () => {
    const feature = 'feature-next-ui';
    const match = publishedRelease('2.0.0-feature-next-ui.1.0', { channel: feature });
    const absent = publishedRelease('3.0.0-feature-next-ui.1.0', {
      channel: feature,
      platform_available: false,
    });
    const stable = publishedRelease('3.0.0');
    expect(
      recommendedRelease({ versions: [stable, absent, match], effectiveChannel: feature }),
    ).toBe(match);
    expect(recommendedRelease({ versions: [stable, absent], effectiveChannel: feature })).toBe(
      stable,
    );
  });

  it('does not recommend prereleases on stable or when falling back from a feature channel', () => {
    const stable = publishedRelease('2.0.0');
    const versions = [publishedRelease('3.0.0-beta.1'), stable];
    expect(recommendedRelease({ versions, effectiveChannel: 'stable' })).toBe(stable);
    expect(recommendedRelease({ versions, effectiveChannel: 'feature-next-ui' })).toBe(stable);
  });

  it('compares the full version of an installed feature release', () => {
    const prefix = '2.1.0-feature-running-with-a-long-release-channel-name';
    const row = installedVersion(`${prefix}.10`);
    expect(releaseVerb(row?.plugin, publishedRelease(`${prefix}.2`))).toBe('Downgrade');
  });

  it('orders numeric prereleases by precedence and does not advertise older packages as updates', () => {
    const row = installedVersion('1.2.0-rc.10');
    expect(releaseVerb(row?.plugin, publishedRelease('1.2.0-rc.2'))).toBe('Downgrade');
    expect(releaseVerb(row?.plugin, publishedRelease('1.2.0'))).toBe('Update');
    expect(hasNewerPublication(row, catalogEntry('alpha', { latest_version: '1.2.0-rc.2' }))).toBe(
      false,
    );
  });
});
