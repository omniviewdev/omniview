import { describe, expect, it } from 'vitest';
import { releases as real } from 'virtual:releases';
import { change } from '../fixtures';
import type { Release } from './types';
import { pluginRelease, releasesOf, tellsAll, withOwn } from './wire';

const schema = 'omniview.release/v1';
const read = (value: unknown) => releasesOf(JSON.stringify(value));
const one = (change: Record<string, unknown>) =>
  read([{ schema, version: '0.38.0', changes: [{ id: 'a', title: 'A', ...change }] }])[0]
    ?.changes[0];

describe('the releases of the update service', () => {
  it('come out as this build has its own', () => {
    const own = real.filter(({ version }) => version !== 'next');
    const clean = own.map(
      ({ version, areas, changes, date, headline, summary, why, base, maintenance }) =>
        JSON.parse(
          JSON.stringify({
            version,
            areas,
            changes,
            date,
            headline,
            summary,
            why,
            base,
            maintenance,
          }),
        ),
    );
    // A field that no window reads is left out.
    const known = read(own);
    expect(known.length).toBe(own.length);
    for (const [index, release] of known.entries()) {
      expect(clean[index]).toMatchObject(release);
      expect(release.changes).toHaveLength(own[index]!.changes.length);
    }
  });

  it('are read one by one: what is not known is left out, and what is wrong takes nothing else with it', () => {
    expect(
      read([
        { schema, version: '0.38.0', changes: [{ id: 'a', title: 'A' }, { title: 'no name' }, 7] },
        { schema: 'omniview.release/v2', version: '0.39.0', changes: [] },
      ]),
    ).toEqual([
      {
        version: '0.38.0',
        areas: {},
        changes: [{ id: 'a', title: 'A', kind: 'changed', area: '', text: '' }],
        partial: true,
      },
      { version: '0.39.0', areas: {}, changes: [], partial: true },
    ]);
    expect(read({ releases: [] })).toEqual([]);
    expect(() => releasesOf('<html>')).toThrow();
    for (const nameless of [{ schema, version: '<b>', changes: [] }, 'text']) {
      expect(() => read([nameless])).toThrow('no version');
    }
  });

  it('draw a kind of a later version as a change, and a picture only by its hash', () => {
    expect(one({ kind: 'experimental' })?.kind).toBe('changed');
    const media = { file: 'a.webp', width: 10, height: 10, bytes: 5, sha256: 'a'.repeat(64) };
    expect(one({ media })?.media).toEqual(media);
    expect(one({ media: { ...media, sha256: '../../x' } })?.media).toBeUndefined();
    expect(one({ media: { ...media, width: 0 } })?.media).toBeUndefined();
    expect(
      one({
        callouts: [
          { x: 101, y: 4, text: 'out' },
          { x: 5, y: 4, text: 'in' },
        ],
      }),
    ).toMatchObject({ callouts: [{ x: 5, y: 4, text: 'in' }] });
    expect(one({ severity: 'odd', platforms: ['linux', 'beos'], metric: { label: 'x' } })).toEqual({
      id: 'a',
      title: 'A',
      kind: 'changed',
      area: '',
      text: '',
      platforms: ['linux'],
    });
  });
});

describe('the whole way', () => {
  const release = (version: string, base?: string, more: Partial<Release> = {}): Release => ({
    version,
    ...(base === undefined ? {} : { base }),
    areas: {},
    changes: [],
    ...more,
  });
  // Two lines: 0.38.0 was made from 0.37.1, and 0.37 went on.
  const all = [
    release('0.37.0', '0.36.0'),
    release('0.37.1', '0.37.0'),
    release('0.37.2', '0.37.1'),
    release('0.37.3', '0.37.2'),
    release('0.38.0', '0.37.1'),
    release('0.38.1', '0.38.0'),
  ];
  const without = (...gone: readonly string[]) =>
    all.filter(({ version }) => !gone.includes(version));

  it('is told from any version that the notes reach back to', () => {
    for (const from of ['0.36.0', '0.37.0', '0.37.3', '0.38.0', '0.38.1']) {
      expect(tellsAll(all, from, '0.38.1'), from).toBe(true);
    }
  });

  it('is not told where nobody wrote of a version on it: what it held is not known', () => {
    expect(tellsAll(without('0.37.3'), '0.37.3', '0.38.1')).toBe(false);
    expect(tellsAll(without('0.37.1'), '0.37.0', '0.38.1')).toBe(false);
    expect(tellsAll(all, '0.38.0-rc.1', '0.38.1')).toBe(false);
  });

  it('is told with what the app carries itself, where the notes of its version never went out', () => {
    const leak = release('0.37.3', '0.37.2', { changes: [change('leak')] });
    const mine = [release('0.37.1', '0.37.0', { headline: 'Old words' }), leak, release('next')];
    const both = withOwn(without('0.37.3'), mine, '0.37.3');
    expect(both.map(({ version }) => version)).toEqual(all.map(({ version }) => version));
    expect(both).toContain(leak);
    // What was sent can be corrected since. One that this app cannot read whole is better told by its own.
    expect(both.find(({ version }) => version === '0.37.1')?.headline).toBeUndefined();
    expect(tellsAll(both, '0.37.3', '0.38.1')).toBe(true);
    const newer = all.map((one) =>
      one.version === '0.37.3' ? { ...one, partial: true as const } : one,
    );
    expect(withOwn(newer, mine, '0.37.3')).toContain(leak);
    expect(withOwn(without('0.37.3'), mine, '0.37.2')).not.toContain(leak);
  });

  it('ends where a release names one that is not older as its base', () => {
    const round = [release('0.38.0', '0.38.1'), release('0.38.1', '0.38.0')];
    expect(tellsAll(round, '0.38.0', '0.38.1')).toBe(true);
    expect(tellsAll([release('0.38.0', '0.38.0')], '0.37.0', '0.38.0')).toBe(false);
  });

  it('is not told where it begins before the notes, or does not meet in them', () => {
    expect(tellsAll(all, '0.35.0', '0.38.1')).toBe(false);
    expect(tellsAll(all, '0.0.0-dev', '0.38.1')).toBe(false);
    expect(tellsAll(all, '0.37.0', '0.39.0')).toBe(false);
    // Only the newest are kept: what 0.38.0 has of 0.37 is not said any more.
    expect(tellsAll(without('0.37.0', '0.37.1', '0.37.2'), '0.37.3', '0.38.1')).toBe(false);
  });

  it('is not told by one that is there twice, or that could not be read, on either side', () => {
    expect(tellsAll([...all, release('0.38.0', '0.37.1')], '0.37.1', '0.38.1')).toBe(false);
    const broken = (at: string) =>
      all.map((one) => (one.version === at ? { ...one, partial: true as const } : one));
    expect(tellsAll(broken('0.38.0'), '0.37.1', '0.38.1')).toBe(false);
    expect(tellsAll(broken('0.37.3'), '0.37.3', '0.38.1')).toBe(false);
    expect(tellsAll(broken('0.37.0'), '0.37.1', '0.38.1')).toBe(true);
  });
});

describe('pluginRelease', () => {
  const sent = (more: Record<string, unknown> = {}) =>
    JSON.stringify({
      schema: 'omniview.release/v1',
      version: '1.2.0',
      areas: { helm: { label: 'Helm', icon: 'package' } },
      changes: [{ id: 'a', kind: 'new', area: 'helm', title: 'A', text: 'B.' }],
      ...more,
    });

  it('reads the release of a version, and of its candidate', () => {
    for (const version of ['1.2.0', '1.2.0-rc.1']) {
      expect(pluginRelease(sent(), version)?.changes).toHaveLength(1);
    }
  });

  it('reads nothing that is not the whole release of that version', () => {
    for (const answer of [
      undefined,
      '',
      'null',
      '[]',
      '{',
      sent({ version: '1.1.0' }),
      sent({ version: 7 }),
      sent({ schema: 'omniview.release/v2' }),
      sent({ changes: [{ id: 'a' }] }),
      sent({ changes: {} }),
      sent({ handwritten: true, changes: [] }),
      sent({ summary: ['Warning'] }),
      ...[
        { platforms: ['Linux'] },
        { platforms: [] },
        { platforms: 'linux' },
        { audience: 'everybody' },
        { kind: 'broken' },
        { kind: undefined },
        { metric: { label: 'Start', before: 1e13, after: 1, unit: 's' } },
        { metric: { label: 'Start', before: 'slow', after: 1 } },
        { metric: { before: 2, after: 1 } },
        { breaking: 'true' },
        { severity: 'terrible' },
        { when: 'soon' },
        { action: ['Rebuild'] },
        { text: 7 },
      ].map((odd) => sent({ changes: [{ id: 'a', kind: 'new', title: 'A', ...odd }] })),
      sent({ maintenance: { changes: 1, dependencies: [{ name: 'a', to: '2' }] } }),
      sent({
        changes: Array.from({ length: 301 }, (_, i) => ({ id: `c${i}`, kind: 'new', title: 'A' })),
      }),
      sent({
        changes: [
          { id: 'a', title: 'A' },
          { id: 'a', title: 'B' },
        ],
      }),
    ]) {
      expect(pluginRelease(answer, '1.2.0'), answer).toBeUndefined();
    }
  });
});
