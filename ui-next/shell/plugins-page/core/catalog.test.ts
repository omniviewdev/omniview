import { THEME_FAMILY_CONTRACT } from '@omniviewdev/kit/theme';
import { describe, expect, it } from 'vitest';
import {
  channelBuilds,
  facetValues,
  hasNewerPublication,
  listEntry,
  recommendedRelease,
  releaseVerb,
  visibleIds,
  type ReleaseHistory,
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
  it('takes the newest supported build of the effective feature channel until a stable package is newer, or the channel has none', () => {
    const feature = 'feature-next-ui';
    const match = publishedRelease('2.0.0-feature-next-ui.1.0', { channel: feature });
    const absent = publishedRelease('3.0.0-feature-next-ui.1.0', {
      channel: feature,
      platform_available: false,
    });
    const stable = publishedRelease('3.0.0');
    const behind = publishedRelease('1.9.0');
    expect(
      recommendedRelease({ versions: [behind, absent, match], effectiveChannel: feature }),
    ).toBe(match);
    expect(
      recommendedRelease({ versions: [stable, absent, match], effectiveChannel: feature }),
    ).toBe(stable);
    expect(recommendedRelease({ versions: [stable, absent], effectiveChannel: feature })).toBe(
      stable,
    );
  });

  it('recommends stable to a plugin on a channel only once it is newer than the newest build of the channel', () => {
    const channel = 'feature-rc';
    const stable = publishedRelease('1.0.0');
    const older = publishedRelease('1.0.0-feature-rc.9.1', { channel });
    const newer = publishedRelease('1.1.0-feature-rc.1.1', { channel });
    const history = (versions: ReleaseHistory['versions'], more = false) => ({
      versions,
      effectiveChannel: channel,
      more,
    });
    expect(recommendedRelease(history([older, stable]))).toBe(stable);
    expect(recommendedRelease(history([stable, newer]))).toBe(newer);
    expect(recommendedRelease(history([stable], true))).toBeUndefined();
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

describe('a plugin that has only channel builds', () => {
  const channel = 'feature-rc';
  const build = { channel, version: '0.1.0-feature-rc.1.1', published_at: '2026-12-20T00:00:00Z' };
  const candidate = catalogEntry('harbor', {
    latest_version: '',
    latest_release_at: '',
    channel_builds: [build],
  });

  it('is never a newer release, and sorts by the date of its newest build', () => {
    expect(hasNewerPublication(installedVersion('0.1.0'), candidate)).toBe(false);
    const entries = [
      catalogEntry('undated', { latest_release_at: null }),
      candidate,
      catalogEntry('later', { latest_release_at: '2026-12-24T00:00:00Z' }),
      catalogEntry('earlier', { latest_release_at: '2026-12-01T00:00:00Z' }),
    ].map((entry) => listEntry(entry.id, undefined, entry, 'registry'));
    expect(visibleIds(entries, 'registry', '', {}, 'updated')).toEqual([
      'later',
      'harbor',
      'earlier',
      'undated',
    ]);
  });

  it('puts the channel with the newest build first', () => {
    const newer = { channel: 'feature-zeta', version: '0.10.0-feature-zeta.1.1' };
    expect(
      channelBuilds(catalogEntry('harbor', { channel_builds: [build, newer] })).map(
        (item) => item.channel,
      ),
    ).toEqual(['feature-zeta', channel]);
    expect(channelBuilds(catalogEntry('berry'))).toEqual([]);
  });

  it('is offered the newest usable build of the channel asked for, and nothing of another', () => {
    const absent = publishedRelease('0.1.0-feature-rc.2.1', { channel, platform_available: false });
    const match = publishedRelease(build.version, { channel });
    const history = {
      versions: [absent, publishedRelease('1.0.0'), match],
      effectiveChannel: 'stable',
    };
    expect(recommendedRelease(history, channel)).toBe(match);
    expect(recommendedRelease(history, 'feature-other')).toBeUndefined();
  });
});
