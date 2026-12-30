import { diffRecords, justBefore, parseInstant } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import type { ReadCoverageResult, ReadDetails, ReadVersion } from './read';
import {
  attributeFacts,
  labelItemsOf,
  MOST_DETAILS,
  MOST_ITEMS,
  recordedOfVersion,
  versionAt,
} from './recorded';
import {
  defaultVersionRow,
  gapSpansOf,
  instantOfVersionRow,
  versionDetailOf,
  versionRowsOf,
  versionsCompare,
  type VersionCompare,
  type VersionDetail,
  type VersionRowEntry,
  type VersionRows,
  type VersionWords,
} from './versions';

// The versions of a resource as the History view lists them, and what one version says in full: rows are made from what the history returned and nothing else, so a removal, a return, a gap and a first version are each what they are. The words are a test's own.

const WORDS: VersionWords = {
  firstRecorded: 'First recorded',
  returned: 'Returned',
  recreated: 'Replaced',
  changed: 'Changed',
  removed: 'Removed',
  noLongerListed: 'No longer listed',
  chip: {
    added: (key) => `${key} added`,
    removed: (key) => `${key} removed`,
    changed: (key, from, to) => `${key} ${from} → ${to}`,
    changedKey: (key) => `${key} changed`,
  },
  chipLabel: {
    added: (key) => `Label ${key} added`,
    removed: (key) => `Label ${key} removed`,
    changedKey: (key) => `Label ${key} changed`,
  },
  chipLabels: (count) => `Labels ${String(count)}`,
  chipByName: (count) => `By name only ${String(count)}`,
  chipDetails: (count) => `Details ${String(count)}`,
  gapReason: 'Not watching',
  groupDetails: 'Details',
  groupLabels: 'Labels',
  earlierVersion: 'Earlier version',
  thisVersion: 'This version',
  lastVersion: 'Last version',
  removedEnd: 'Removed',
  byNameOnly: 'Value not kept',
  compare: { endA: 'Earlier time', endB: 'Later time', endNow: 'Later time: now' },
};

const OTHER_WORDS: VersionWords = {
  ...WORDS,
  changed: 'Modifié',
  byNameOnly: 'Valeur non gardée',
  thisVersion: 'Cette version',
};

// The kit's functions that the helpers call are the caller's, as a window and a plugin hand them over.
const KIT = { diffRecords, justBefore, parseInstant };

const rowsOf = (
  input: {
    readonly versions: readonly ReadVersion[];
    readonly complete: boolean;
    readonly gaps: readonly { readonly from: string; readonly to: string }[] | undefined;
    readonly historyStart: string;
  },
  words = WORDS,
): VersionRows => versionRowsOf({ ...input, words, kit: KIT });

const version = (from: string, to = '', overrides: Partial<ReadVersion> = {}): ReadVersion => ({
  from,
  to,
  incarnation: '',
  labels: { app: 'checkout' },
  withheldLabels: [],
  attributes: { phase: 'Running', restarts: 1 },
  endReason: to === '' ? '' : 'changed',
  sourceRevision: '',
  eventTime: '',
  endEventTime: '',
  fromGap: '',
  toGap: '',
  ...overrides,
});

const coverageResult = (populations: ReadCoverageResult['populations']): ReadCoverageResult => ({
  populations,
});

const at = (n: number): string => `${String(n)}000000000000`;
const titles = (rows: VersionRows['rows']): string[] =>
  rows.map((row) => (row.kind === 'change' ? row.title : row.kind));

describe('the rows of the list of versions', () => {
  it('lists them newest first: the oldest as the first recorded, the others by what changed in them', () => {
    const list = [
      version(at(3), '', {
        labels: { app: 'checkout', tier: 'web' },
        attributes: { phase: 'Running', restarts: 2 },
      }),
      version(at(2), at(3), { attributes: { phase: 'Running', restarts: 2 } }),
      version(at(1), at(2)),
    ];
    const { rows } = rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' });

    expect(titles(rows)).toEqual([WORDS.changed, WORDS.changed, WORDS.firstRecorded]);
    expect(rows.map((row) => row.id)).toEqual([`v:${at(3)}`, `v:${at(2)}`, `v:${at(1)}`]);
  });

  it('leaves the word “Changed” off a changed version whose chips say what changed, and keeps the words of an event or of a version with no chips', () => {
    const list = [
      version(at(3), '', { labels: { app: 'checkout' }, attributes: { restarts: 2 } }),
      version(at(2), at(3), { labels: { app: 'checkout' }, attributes: { restarts: 1 } }),
      version(at(1), at(2), { labels: { app: 'checkout' }, attributes: { restarts: 1 } }),
    ];
    const rows = rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' }).rows.filter(
      (row) => row.kind === 'change',
    );

    expect(rows.map((row) => row.title)).toEqual([
      WORDS.changed,
      WORDS.changed,
      WORDS.firstRecorded,
    ]);
    expect(rows[0]?.chips?.length).toBeGreaterThan(0);
    expect(rows[0]?.showTitle).toBe(false);
    expect(rows[1]?.chips).toBeUndefined();
    expect(rows[1]?.showTitle).toBeUndefined();
    expect(rows[2]?.showTitle).toBeUndefined();
  });

  it('draws a removal as a row of its own, and the version after it as back after it was removed', () => {
    const list = [version(at(5), ''), version(at(1), at(3), { endReason: 'removed' })];
    const { rows } = rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' });

    expect(titles(rows)).toEqual([WORDS.returned, WORDS.removed, WORDS.firstRecorded]);
  });

  it('says a resource that is no longer listed is that, and not that it was removed', () => {
    const list = [version(at(1), at(3), { endReason: 'absent' })];

    expect(
      titles(rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' }).rows),
    ).toEqual([WORDS.noLongerListed, WORDS.firstRecorded]);
  });

  it('keeps a gap in line where it fell, and leaves the first version out of a list that has older ones to read', () => {
    const list = [version(at(5), ''), version(at(2), at(5))];
    const gap = { from: at(3), to: at(4) };

    expect(
      titles(rowsOf({ versions: list, complete: true, gaps: [gap], historyStart: '' }).rows),
    ).toEqual([WORDS.changed, 'gap', WORDS.firstRecorded]);
    expect(
      titles(rowsOf({ versions: list, complete: false, gaps: [gap], historyStart: '' }).rows),
    ).not.toContain(WORDS.firstRecorded);
  });

  it('leaves out a gap that ended before the resource was first seen, and keeps the one its first version was found after', () => {
    const early = { from: at(1), to: at(2) };
    const before = [version(at(5), '')];
    expect(
      titles(rowsOf({ versions: before, complete: true, gaps: [early], historyStart: '' }).rows),
    ).toEqual([WORDS.firstRecorded]);

    const found = [version(at(5), '', { fromGap: at(3) })];
    expect(
      titles(
        rowsOf({
          versions: found,
          complete: true,
          gaps: [early, { from: at(3), to: at(5) }],
          historyStart: '',
        }).rows,
      ),
    ).toEqual([WORDS.firstRecorded, 'gap']);
  });

  it('leaves out a gap that began after the resource was removed, and keeps the one the removal was found in', () => {
    const removed = [version(at(1), at(3), { endReason: 'removed' })];
    const after = { from: at(4), to: at(5) };
    const around = { from: at(2), to: at(4) };

    expect(
      titles(
        rowsOf({ versions: removed, complete: true, gaps: [after, around], historyStart: '' }).rows,
      ),
    ).toEqual(['gap', WORDS.removed, WORDS.firstRecorded]);
  });

  it('ends a complete list with the start of the history, and not a list that has more to read', () => {
    const list = [version(at(2), '')];

    expect(
      rowsOf({ versions: list, complete: true, gaps: [], historyStart: at(1) }).rows.at(-1),
    ).toMatchObject({ kind: 'start' });
    expect(
      rowsOf({ versions: list, complete: false, gaps: [], historyStart: at(1) }).rows.some(
        (row) => row.kind === 'start',
      ),
    ).toBe(false);
  });

  it('reads the gaps of every population a coverage read names', () => {
    const populations = [
      {
        population: { type: 'widgets', scope: '' },
        firstObserved: at(0),
        observedSince: '',
        gaps: [{ from: at(1), to: at(2) }],
      },
      {
        population: { type: 'sprockets', scope: '' },
        firstObserved: at(0),
        observedSince: '',
        gaps: [],
      },
    ];

    expect(gapSpansOf(coverageResult(populations))).toEqual([{ from: at(1), to: at(2) }]);
  });

  it('says the words it is given, whoever asks: the rows of two callers of one list do not share words', () => {
    const list = [version(at(3), ''), version(at(1), at(3))];

    expect(
      titles(rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' }).rows),
    ).toEqual([WORDS.changed, WORDS.firstRecorded]);
    expect(
      titles(
        rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' }, OTHER_WORDS).rows,
      ),
    ).toEqual([OTHER_WORDS.changed, OTHER_WORDS.firstRecorded]);
  });
});

describe('what one version says', () => {
  const NEWEST = version(at(3), '');
  const OLDER = version(at(1), at(3));
  const detailOf = (
    entry: VersionRowEntry,
    details: ReadDetails | undefined,
    words = WORDS,
  ): VersionDetail => versionDetailOf(entry, details, words, KIT);
  const compareOf = (
    before: ReadVersion,
    after: ReadVersion,
    ends: { readonly a: string; readonly b: string },
    details: ReadDetails | undefined = 'recorded',
  ): VersionCompare => versionsCompare(before, after, ends, details, WORDS, KIT);

  it('selects the version that is current when no time is asked, the one that was current at the time asked, and the newest row of a resource that is gone', () => {
    const live = rowsOf({ versions: [NEWEST, OLDER], complete: true, gaps: [], historyStart: '' });

    expect(defaultVersionRow(live, [NEWEST, OLDER], undefined, KIT)).toBe(`v:${at(3)}`);
    expect(defaultVersionRow(live, [NEWEST, OLDER], at(2), KIT)).toBe(`v:${at(1)}`);

    const gone = [version(at(1), at(3), { endReason: 'removed' })];
    expect(
      defaultVersionRow(
        rowsOf({ versions: gone, complete: true, gaps: [], historyStart: '' }),
        gone,
        undefined,
        KIT,
      ),
    ).toBe(`r:${at(3)}`);
  });

  it('compares it with the version before it, and says that the first has none and that an older one has not been read', () => {
    const complete = rowsOf({
      versions: [NEWEST, OLDER],
      complete: true,
      gaps: [],
      historyStart: '',
    });
    const partial = rowsOf({
      versions: [NEWEST, OLDER],
      complete: false,
      gaps: [],
      historyStart: '',
    });

    expect(detailOf(complete.entries.get(`v:${at(3)}`)!, 'recorded').compare.kind).toBe('diff');
    expect(detailOf(complete.entries.get(`v:${at(1)}`)!, 'recorded').compare.kind).toBe('first');
    expect(detailOf(partial.entries.get(`v:${at(1)}`)!, 'recorded').compare.kind).toBe('unread');
  });

  it('compares nothing of a kind that records only identity and relationships', () => {
    const list = rowsOf({ versions: [NEWEST, OLDER], complete: true, gaps: [], historyStart: '' });

    expect(detailOf(list.entries.get(`v:${at(3)}`)!, 'sensitive').compare).toEqual({
      kind: 'sensitive',
    });
  });

  it('draws the stretch a version found after a gap lies in, and no time, on the end of a comparison', () => {
    const before = version(at(1), at(3));
    const after = version(at(5), '', {
      fromGap: at(4),
      attributes: { phase: 'Running', restarts: 3 },
    });
    const list = rowsOf({ versions: [after, before], complete: true, gaps: [], historyStart: '' });
    const { compare } = detailOf(list.entries.get(`v:${at(5)}`)!, 'recorded');

    expect(compare).toMatchObject({
      kind: 'diff',
      before: { label: WORDS.earlierVersion, at: at(1) },
      after: { label: WORDS.thisVersion, between: { from: at(4), to: at(5) } },
    });
    expect(compare.kind === 'diff' ? compare.after.at : 'not a comparison').toBeUndefined();
  });

  it('compares a label whose value is withheld by its name alone: said as recorded by name only, never as empty or unchanged', () => {
    const before = version(at(1), at(2), {
      labels: { app: 'checkout' },
      withheldLabels: ['owner'],
    });
    const after = version(at(2), '', {
      labels: { app: 'checkout' },
      withheldLabels: ['owner', 'team'],
    });
    const list = rowsOf({ versions: [after, before], complete: true, gaps: [], historyStart: '' });
    const { compare } = detailOf(list.entries.get(`v:${at(2)}`)!, 'recorded');

    expect(compare.kind).toBe('diff');
    const labels =
      compare.kind === 'diff' ? compare.groups.find((group) => group.id === 'labels') : undefined;
    expect(JSON.stringify(labels?.rows)).toContain(WORDS.byNameOnly);
    expect(JSON.stringify(labels?.rows)).toContain('team');
    expect(labels?.counts?.added).toBe(1);
  });

  it('says a label held by name only in the words of whoever asks, though the same versions were compared for another before', () => {
    const before = version(at(1), at(2), {
      labels: { app: 'checkout' },
      withheldLabels: ['owner'],
    });
    const after = version(at(2), '', {
      labels: { app: 'checkout' },
      withheldLabels: ['owner', 'team'],
    });
    const first = rowsOf({ versions: [after, before], complete: true, gaps: [], historyStart: '' });
    const second = rowsOf(
      { versions: [after, before], complete: true, gaps: [], historyStart: '' },
      OTHER_WORDS,
    );
    const said = (rows: VersionRows, words: VersionWords): string => {
      const { compare } = detailOf(rows.entries.get(`v:${at(2)}`)!, 'recorded', words);
      return JSON.stringify(compare.kind === 'diff' ? compare.groups : []);
    };

    expect(said(first, WORDS)).toContain(WORDS.byNameOnly);
    expect(said(second, OTHER_WORDS)).toContain(OTHER_WORDS.byNameOnly);
    expect(said(second, OTHER_WORDS)).not.toContain(WORDS.byNameOnly);
  });

  it('compares two times of a resource under the words of the comparison, the later one being now when the page follows the live state', () => {
    const [earlier, later] = [
      version(at(1), at(2)),
      version(at(2), '', { attributes: { phase: 'Running', restarts: 2 } }),
    ];
    const live = compareOf(earlier, later, { a: at(1), b: 'live' });
    const fixed = compareOf(earlier, later, { a: at(1), b: at(3) });

    expect(live).toMatchObject({
      kind: 'diff',
      before: { label: WORDS.compare.endA, at: at(1) },
      after: { label: WORDS.compare.endNow },
    });
    expect(fixed).toMatchObject({ kind: 'diff', after: { label: WORDS.compare.endB, at: at(3) } });
    expect(compareOf(earlier, later, { a: at(1), b: 'live' }, 'sensitive')).toEqual({
      kind: 'sensitive',
    });
  });

  it('shows the graph at the time a version began, and just before a removal', () => {
    const list = rowsOf({
      versions: [version(at(5), ''), version(at(1), at(3), { endReason: 'removed' })],
      complete: true,
      gaps: [],
      historyStart: '',
    });

    expect(instantOfVersionRow(list.entries.get(`v:${at(5)}`)!, KIT)).toBe(at(5));
    expect(instantOfVersionRow(list.entries.get(`r:${at(3)}`)!, KIT)).toBe(
      String(BigInt(at(3)) - 1n),
    );
  });
});

describe('the version of a resource at an instant', () => {
  const list = [version('300', ''), version('200', '300'), version('100', '200')];

  it('is the current one for now, and the one whose interval holds the instant for a time', () => {
    expect(versionAt(list, undefined, KIT)?.from).toBe('300');
    expect(versionAt(list, '250', KIT)?.from).toBe('200');
    expect(versionAt(list, '200', KIT)?.from).toBe('200');
    expect(versionAt(list, '300', KIT)?.from).toBe('300');
    expect(versionAt(list, '999', KIT)?.from).toBe('300');
  });

  it('is none for a time before the first, and none for now when the newest has ended', () => {
    expect(versionAt(list, '50', KIT)).toBeUndefined();
    expect(versionAt([version('100', '200')], undefined, KIT)).toBeUndefined();
  });
});

describe('what was recorded of a version', () => {
  it('has its labels in order of key, a label with no value being the key alone', () => {
    expect(labelItemsOf({ tier: 'backend', app: 'checkout' })).toEqual([
      { key: 'app', value: 'checkout' },
      { key: 'tier', value: 'backend' },
    ]);
  });

  it('has a line for each key of its details, nested ones as text, and nothing recorded as a value of nothing', () => {
    expect(
      attributeFacts({
        phase: 'Running',
        restarts: 1,
        ready: false,
        owner: null,
        ports: [80, 443],
      }),
    ).toEqual({
      facts: [
        { id: 'phase', label: 'phase', value: 'Running', mono: false },
        { id: 'restarts', label: 'restarts', value: '1', mono: false },
        { id: 'ready', label: 'ready', value: 'false', mono: false },
        { id: 'owner', label: 'owner', value: undefined, mono: false },
        {
          id: 'ports',
          label: 'ports',
          value: '80, 443',
          mono: false,
          items: ['80', '443'],
          moreItems: 0,
        },
      ],
      more: 0,
    });
  });

  it('is nothing when the version has no object of details: none were recorded, which is not an empty list', () => {
    for (const attributes of [null, undefined, 'text', 5, [1, 2]]) {
      expect(attributeFacts(attributes)).toBeUndefined();
    }
  });

  it('lists a bounded number of details and says how many it left out', () => {
    const many = Object.fromEntries(
      Array.from({ length: MOST_DETAILS + 7 }, (_, index) => [`k${String(index)}`, index]),
    );
    const facts = attributeFacts(many);
    expect(facts?.facts).toHaveLength(MOST_DETAILS);
    expect(facts?.more).toBe(7);
  });

  it('cuts a very long value', () => {
    const value = attributeFacts({ blob: 'x'.repeat(1000) })?.facts[0]?.value;
    expect(value).toHaveLength(240);
    expect(value?.endsWith('…')).toBe(true);
  });

  it('has the items of a list of scalars, and keeps an object, a list with an object in it and an empty list as text', () => {
    const facts = attributeFacts({
      images: ['docker.io/library/busybox', 'sidecar:1'],
      limits: { cpu: '1' },
      mixed: [1, { a: 2 }],
      none: [],
    })?.facts;
    expect(facts?.[0]).toEqual({
      id: 'images',
      label: 'images',
      value: 'docker.io/library/busybox, sidecar:1',
      mono: false,
      items: ['docker.io/library/busybox', 'sidecar:1'],
      moreItems: 0,
    });
    expect(facts?.slice(1)).toEqual([
      { id: 'limits', label: 'limits', value: '{"cpu":"1"}', mono: false },
      { id: 'mixed', label: 'mixed', value: '[1,{"a":2}]', mono: false },
      { id: 'none', label: 'none', value: '[]', mono: false },
    ]);
  });

  it('lists a dozen items at most of a long list, and says how many were left out', () => {
    const facts = attributeFacts({
      ports: Array.from({ length: MOST_ITEMS + 5 }, (_, index) => index),
    })?.facts;
    expect(facts?.[0]?.items).toHaveLength(MOST_ITEMS);
    expect(facts?.[0]?.moreItems).toBe(5);
  });

  it('is its labels, the keys of the labels it holds by name alone, its details, and when it began and ended, with the gaps those were found after', () => {
    const recorded = recordedOfVersion(
      version('200', '300', {
        endReason: 'removed',
        fromGap: '150',
        toGap: '260',
        labels: { app: 'checkout' },
        withheldLabels: ['owner'],
      }),
    );
    expect(recorded).toMatchObject({
      labels: [{ key: 'app', value: 'checkout' }],
      withheldLabels: [{ key: 'owner' }],
      began: { at: '200', after: '150' },
      ended: { when: { at: '300', after: '260' }, reason: 'removed' },
    });
    expect(recordedOfVersion(version('200', '', { attributes: null })).attributes).toBeUndefined();
    expect(recordedOfVersion(version('200', '', { attributes: {} })).attributes).toEqual([]);
    expect(recordedOfVersion(version('200', '')).ended).toBeUndefined();
  });
});
