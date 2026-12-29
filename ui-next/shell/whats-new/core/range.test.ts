import { describe, expect, it } from 'vitest';
import { compareVersions, knownVersion, NEXT, rangeOf } from './range';
import type { Change, Release } from './types';
import { forPerson, isFor } from './view';

const change = (id: string, more: Partial<Change> = {}): Change => ({
  id,
  kind: 'new',
  area: 'shell',
  title: id,
  text: 'What it is.',
  ...more,
});
const release = (version: string, changes: Change[], more: Partial<Release> = {}): Release => ({
  version,
  areas: {},
  changes,
  ...more,
});
const ids = (changes: readonly Change[]): string[] => changes.map(({ id }) => id);

const RELEASES = [
  release('0.36.0', [change('old')]),
  release('0.37.0', [change('topology'), change('panes-gone', { kind: 'removed' })]),
  release('0.37.1', [
    change('topology-crash', { kind: 'fixed', since: '0.37.0' }),
    change('rail', { kind: 'fixed', since: '0.35.0' }),
    change('leak', { kind: 'security', since: '0.37.0' }),
  ]),
  release('0.38.0', [change('search')], { base: '0.37.0' }),
];

describe('what is new since a version', () => {
  it('merges the versions that were skipped, and leaves out a fault nobody had', () => {
    const range = rangeOf(RELEASES, '0.36.0', '0.37.1');
    expect(ids(range.changes)).toEqual(['topology', 'panes-gone', 'rail', 'leak']);
    expect(ids(range.folded)).toEqual(['topology-crash']);
    expect(range.passed.map(({ version }) => version)).toEqual(['0.37.0', '0.37.1']);
  });

  it('tells the fix to somebody who had the fault', () => {
    expect(ids(rangeOf(RELEASES, '0.37.0', '0.37.1').changes)).toContain('topology-crash');
  });

  it('knows a line by what it was made from: a fix of a patch can be missing in the next minor', () => {
    const range = rangeOf(RELEASES, '0.37.1', '0.38.0');
    expect(ids(range.changes)).toEqual(['search']);
    expect(ids(range.missing)).toEqual(['topology-crash', 'rail', 'leak']);
  });

  it('says what a way back takes away', () => {
    const range = rangeOf(RELEASES, '0.38.0', '0.37.0');
    expect(range.changes).toEqual([]);
    expect(ids(range.missing)).toEqual(['search']);
  });

  it('takes a version it has no notes of as the one before it', () => {
    expect(ids(rangeOf(RELEASES, '0.36.2', '0.37.0').changes)).toEqual(['topology', 'panes-gone']);
  });

  it('does not tell what came and went, or what another change replaced', () => {
    const range = rangeOf(
      [
        ...RELEASES,
        release(NEXT, [
          change('try'),
          change('try-gone', { kind: 'removed', removes: 'try' }),
          change('a'),
          change('b', { replaces: 'a' }),
        ]),
      ],
      '0.38.0',
      NEXT,
    );
    expect(ids(range.changes)).toEqual(['b']);
  });

  it('leaves out a known issue that a later release here fixed', () => {
    const all = [
      release('0.37.0', [change('lost', { kind: 'known' })]),
      release('0.38.0', [change('kept', { kind: 'fixed', fixes: 'lost' })]),
    ];
    const range = rangeOf(all, '0.36.0', '0.38.0');
    expect([ids(range.changes), ids(range.folded)]).toEqual([['kept'], ['lost']]);
  });

  it('keeps a step and a security fix that a later change replaces', () => {
    const all = [
      release('0.38.0', [change('login', { action: 'Sign in again.' })]),
      release('0.38.1', [change('login-2', { kind: 'improved', replaces: 'login' })]),
    ];
    expect(ids(rangeOf(all, '0.37.0', '0.38.1').changes)).toEqual(['login', 'login-2']);
  });

  it('does not ask a person to do without what they never had', () => {
    const all = [
      release('0.38.0', [change('try')]),
      release('0.39.0', [
        change('gone', { kind: 'removed', breaking: true, action: 'Move.', removes: 'try' }),
      ]),
    ];
    expect(rangeOf(all, '0.37.0', '0.39.0').changes).toEqual([]);
    expect(ids(rangeOf(all, '0.38.0', '0.39.0').changes)).toEqual(['gone']);
  });

  it('folds nothing for a change that is about another system', () => {
    const all = [
      release('0.38.0', [change('siri')]),
      release('0.38.1', [
        change('gone', { kind: 'removed', platforms: ['linux'], removes: 'siri' }),
      ]),
    ];
    const on = (platform: 'linux' | 'macos') =>
      ids(forPerson(rangeOf(all, '0.37.0', '0.38.1', isFor(platform)).changes, platform));
    expect([on('macos'), on('linux')]).toEqual([['siri'], []]);
  });

  it('does not take a change that names itself for another', () => {
    const all = [release('0.38.0', [change('a', { replaces: 'a' }), change('b', { fixes: 'b' })])];
    expect(ids(rangeOf(all, '0.37.0', '0.38.0').changes)).toEqual(['a', 'b']);
  });

  it('tells a change once that came on two lines', () => {
    const all = [
      release('0.37.0', []),
      release('0.37.1', [change('leak', { kind: 'security' })]),
      release('0.38.0', [change('leak', { kind: 'security' })], { base: '0.37.0' }),
      release('0.38.1', [change('x')]),
    ];
    expect(ids(rangeOf(all, '0.36.0', '0.38.1').changes)).toEqual(['leak', 'x']);
    expect(rangeOf(all, '0.37.1', '0.38.0').changes).toEqual([]);
    expect(rangeOf(all, '0.37.1', '0.38.0').missing).toEqual([]);
  });

  it.each(['0.38.0', '0.39.0', 'nonsense', '9.9.9'])(
    'stays on its feet where a release names %s as what it was made from',
    (base) => {
      const all = [release('0.37.0', [change('a')]), release('0.38.0', [change('b')], { base })];
      expect(ids(rangeOf(all, '0.36.0', '0.38.0').changes)).toContain('b');
    },
  );
});

it('orders versions by number, a pre-release before its release, what waits last', () => {
  expect([NEXT, '0.38.0', '0.9.0', '0.38.0-rc.1', '0.37.10'].sort(compareVersions)).toEqual([
    '0.9.0',
    '0.37.10',
    '0.38.0-rc.1',
    '0.38.0',
    NEXT,
  ]);
});

it('compares the parts of a pre-release as numbers, and leaves a build out', () => {
  expect(['0.38.0-rc.10', '0.38.0-rc.2', '0.38.0-rc', '0.38.0-1'].sort(compareVersions)).toEqual([
    '0.38.0-1',
    '0.38.0-rc',
    '0.38.0-rc.2',
    '0.38.0-rc.10',
  ]);
  expect(compareVersions('0.38.0+abc', '0.38.0+b.1')).toBe(0);
});

it('knows a release, takes a build between two as what waits, the newest one before it for one nobody wrote of, and says when it has none', () => {
  const all = [...RELEASES, release(NEXT, [])];
  expect(knownVersion(all, '0.37.1')).toBe('0.37.1');
  expect(knownVersion(all, '0.39.0-nightly.12')).toBe(NEXT);
  expect(knownVersion(all, '0.38.0-rc.2')).toBe('0.38.0');
  expect(knownVersion(all, '0.0.0')).toBe(NEXT);
  expect(knownVersion(all, 'dev')).toBe(NEXT);
  expect(knownVersion(all, '0.38.1')).toBe('0.38.0');
  expect(knownVersion(all, '0.35.0')).toBeUndefined();
  // Where the notes have nothing of its own, it is the release before it.
  expect(knownVersion(RELEASES, '0.39.0-nightly.12')).toBe('0.38.0');
  expect(knownVersion(RELEASES, '0.0.0')).toBeUndefined();
});
