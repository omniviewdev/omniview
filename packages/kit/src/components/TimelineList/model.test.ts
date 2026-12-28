import { describe, expect, it } from 'vitest';
import { instantFromDate } from '../TimeAxis/instant';
import { buildTimeline, estimateSize, faceOf, nextCompare, type FaceContext } from './model';
import type { HistoryGap, TimelineRow } from './types';

/** The instant of an ISO time, in the decimal microseconds the kit takes. */
const at = (iso: string) => instantFromDate(new Date(iso));

const nouns = { noun: 'change', plural: 'changes' };
const utc = { zone: 'UTC', nouns };
const context: FaceContext = { zone: 'UTC', referenceYear: undefined, dense: false };

type Extra = {
  readonly change?: 'created' | 'first-seen' | 'removed' | 'updated' | 'relationship';
  readonly title?: string;
  readonly detail?: string;
  readonly subject?: { readonly type: string; readonly name: string } | undefined;
  readonly chips?: ReadonlyArray<{
    readonly text: string;
    readonly tone?: 'added' | 'removed' | 'changed' | 'info' | 'muted';
  }>;
  readonly between?: { readonly from: string; readonly to: string };
};

/** A change at `iso`, or a change of unknown time when there is none. The row is built in one piece, so it is cast to the union of the two. */
const update = (id: string, iso: string | undefined, extra: Extra = {}): TimelineRow =>
  ({
    kind: 'change',
    id,
    change: 'updated',
    subject: { type: 'Deployment', name: id },
    ...(iso === undefined ? {} : { at: at(iso) }),
    ...extra,
  }) as unknown as TimelineRow;
const gap = (
  id: string,
  from: string,
  to: string,
  reason = 'The connection was lost.',
): HistoryGap => ({ kind: 'gap', id, span: { from: at(from), to: at(to) }, reason });

/** A day header as a line, and a row as its id. */
const outline = (rows: readonly TimelineRow[], options = utc) =>
  buildTimeline(rows, options).entries.map((entry) =>
    entry.type === 'day' ? `# ${entry.label} (${entry.summary})` : entry.row.id,
  );

describe('grouping by day', () => {
  const rows: TimelineRow[] = [
    update('c1', '2026-12-05T09:00:00Z'),
    {
      kind: 'change',
      id: 'u1',
      change: 'updated',
      subject: { type: 'Worker', name: 'w1' },
      between: { from: at('2026-12-04T22:40:00Z'), to: at('2026-12-05T08:50:00Z') },
    },
    gap('g1', '2026-12-04T22:40:00Z', '2026-12-05T08:50:00Z'),
    update('c2', '2026-12-04T14:18:02Z'),
    update('c3', '2026-12-04T14:15:40Z', { change: 'created' }),
  ];

  it('begins a group when the day changes and keeps the rows in the order given', () => {
    expect(outline(rows)).toEqual([
      '# Saturday, Dec 5 (2 changes · 1 gap)',
      'c1',
      'u1',
      'g1',
      '# Friday, Dec 4 (2 changes)',
      'c2',
      'c3',
    ]);
  });

  it('puts a gap, and a change found after one, in the day the gap ended, not the day it began', () => {
    const timeline = buildTimeline(rows, utc);
    const days = timeline.entries.flatMap((entry, index) => (entry.type === 'day' ? [index] : []));
    expect(days).toEqual([0, 4]);
    // The gap began on Dec 4 and sits under Dec 5.
    expect(timeline.headerOf[3]).toBe(0);
  });

  it('numbers the options: every row, never a header', () => {
    const timeline = buildTimeline(rows, utc);
    expect(timeline.options).toEqual([1, 2, 3, 5, 6]);
    expect([...timeline.optionOf]).toEqual([
      ['c1', 0],
      ['u1', 1],
      ['g1', 2],
      ['c2', 3],
      ['c3', 4],
    ]);
    expect(timeline.changes).toBe(4);
    expect(timeline.gaps).toBe(1);
  });

  it('says where each row sits in its day, for the line on the rail', () => {
    const rowEntries = buildTimeline(rows, utc).entries.flatMap((entry) =>
      entry.type === 'row' ? [entry] : [],
    );
    expect(rowEntries.map((entry) => [entry.row.id, entry.first, entry.last])).toEqual([
      ['c1', true, false],
      ['u1', false, false],
      ['g1', false, true],
      ['c2', true, false],
      ['c3', false, true],
    ]);
  });

  it('gives every header a key of its own, even when a day comes twice', () => {
    const again = [
      update('a', '2026-12-05T09:00:00Z'),
      update('b', '2026-12-04T09:00:00Z'),
      update('c', '2026-12-05T08:00:00Z'),
    ];
    const keys = buildTimeline(again, utc).entries.flatMap((entry) =>
      entry.type === 'day' ? [entry.key] : [],
    );
    expect(new Set(keys).size).toBe(3);
  });

  it('reads the day in the zone it is given', () => {
    const late = [update('late', '2026-12-05T02:30:00Z')];
    expect(outline(late)).toEqual(['# Saturday, Dec 5 ()', 'late']);
    expect(outline(late, { zone: 'America/Chicago', nouns })).toEqual([
      '# Friday, Dec 4 ()',
      'late',
    ]);
  });

  it('counts with the nouns it is given', () => {
    const versions = { zone: 'UTC', nouns: { noun: 'version', plural: 'versions' } };
    expect(
      outline(
        [update('c1', '2026-12-05T09:00:00Z'), update('c0', '2026-12-04T09:00:00Z')],
        versions,
      )[0],
    ).toBe('# Saturday, Dec 5 (1 version)');
    expect(
      outline([
        gap('g', '2026-12-05T08:00:00Z', '2026-12-05T09:00:00Z'),
        update('c0', '2026-12-04T09:00:00Z'),
      ])[0],
    ).toBe('# Saturday, Dec 5 (1 gap)');
  });

  it('puts the counts in the headers only when the rows fall on more than one day: in a list of one day the footer is the count, and the headers say none', () => {
    const oneDay = [
      update('c1', '2026-12-05T09:00:00Z'),
      update('c2', '2026-12-05T08:00:00Z'),
      gap('g', '2026-12-05T06:00:00Z', '2026-12-05T07:00:00Z'),
    ];
    expect(outline(oneDay)).toEqual(['# Saturday, Dec 5 ()', 'c1', 'c2', 'g']);
    expect(buildTimeline(oneDay, utc)).toMatchObject({ spansDays: false, changes: 2, gaps: 1 });
    const twoDays = [...oneDay, update('c0', '2026-12-04T09:00:00Z')];
    expect(outline(twoDays)).toEqual([
      '# Saturday, Dec 5 (2 changes · 1 gap)',
      'c1',
      'c2',
      'g',
      '# Friday, Dec 4 (1 change)',
      'c0',
    ]);
    expect(buildTimeline(twoDays, utc)).toMatchObject({ spansDays: true, changes: 3, gaps: 1 });
    // The start of the history counts for nothing, so it standing under a day of its own makes the list no longer than one day.
    const start: TimelineRow = { kind: 'start', id: 's', at: at('2026-12-04T11:40:05Z') };
    expect(outline([...oneDay, start])).toEqual([
      '# Saturday, Dec 5 ()',
      'c1',
      'c2',
      'g',
      '# Friday, Dec 4 ()',
      's',
    ]);
    expect(buildTimeline([...oneDay, start], utc)).toMatchObject({
      spansDays: false,
      changes: 2,
      gaps: 1,
    });
    // A row of no time that comes first is a day of its own, as it is drawn.
    const nameless: TimelineRow = {
      kind: 'change',
      id: 'n',
      change: 'updated',
      subject: { type: 'Worker', name: 'w' },
    };
    expect(buildTimeline([nameless, update('a', '2026-12-05T09:00:00Z')], utc).spansDays).toBe(
      true,
    );
    expect(buildTimeline([], utc).spansDays).toBe(false);
  });

  it('names the year of a day only when it is not the year of the newest time in the list', () => {
    const spanning = [update('new', '2027-01-01T09:00:00Z'), update('old', '2026-12-31T09:00:00Z')];
    expect(outline(spanning)).toEqual([
      '# Friday, Jan 1 (1 change)',
      'new',
      '# Thursday, Dec 31, 2026 (1 change)',
      'old',
    ]);
    expect(buildTimeline(spanning, utc).referenceYear).toBe(2027);
    expect(
      buildTimeline([update('a', '2026-12-05T09:00:00Z'), update('b', '2026-12-04T09:00:00Z')], utc)
        .referenceYear,
    ).toBe(2026);
    expect(buildTimeline([update('none', undefined)], utc).referenceYear).toBeUndefined();
  });

  it('keeps a row with no time in the group it follows, and gives one that comes first a group that says so', () => {
    const nameless: TimelineRow = {
      kind: 'change',
      id: 'n',
      change: 'updated',
      subject: { type: 'Worker', name: 'w' },
    };
    expect(outline([update('a', '2026-12-05T09:00:00Z'), nameless])).toEqual([
      '# Saturday, Dec 5 ()',
      'a',
      'n',
    ]);
    expect(outline([nameless, update('a', '2026-12-05T09:00:00Z')])).toEqual([
      '# Time unknown (1 change)',
      'n',
      '# Saturday, Dec 5 (1 change)',
      'a',
    ]);
  });

  it('treats an instant that is not one, or that no clock can write, as no time at all', () => {
    const broken: TimelineRow = {
      kind: 'change',
      id: 'b',
      at: 'yesterday',
      change: 'updated',
      subject: { type: 'Worker', name: 'w' },
    };
    const beyond: TimelineRow = {
      kind: 'change',
      id: 'c',
      at: '9223372036854775807',
      change: 'updated',
      subject: { type: 'Worker', name: 'w' },
    };
    expect(outline([update('a', '2026-12-05T09:00:00Z'), broken, beyond])).toEqual([
      '# Saturday, Dec 5 ()',
      'a',
      'b',
      'c',
    ]);
    expect(faceOf(broken, context)).toMatchObject({ clock: '~', dated: false });
    expect(faceOf(beyond, context)).toMatchObject({ clock: '~', dated: false });
  });

  it('draws the start of the history in its day without counting it', () => {
    const start: TimelineRow = { kind: 'start', id: 's', at: at('2026-12-04T11:40:05Z') };
    expect(
      outline([update('n', '2026-12-05T09:00:00Z'), update('c', '2026-12-04T14:18:02Z'), start]),
    ).toEqual(['# Saturday, Dec 5 (1 change)', 'n', '# Friday, Dec 4 (1 change)', 'c', 's']);
    expect(outline([start])).toEqual(['# Friday, Dec 4 ()', 's']);
  });

  it('has no entries for no rows', () => {
    const timeline = buildTimeline([], utc);
    expect(timeline.entries).toEqual([]);
    expect(timeline.options).toEqual([]);
  });
});

describe('what a change says', () => {
  const change = update('c1', '2026-12-04T14:18:02Z', {
    chips: [
      { text: 'Image 2.14.0 \u2192 2.15.0', tone: 'changed' },
      { text: 'Labels 3', tone: 'changed' },
    ],
  });

  it('puts the clock in the time column and names the row by the words it draws, in the order it draws them', () => {
    expect(faceOf(change, context)).toMatchObject({
      kind: 'change',
      clock: '14:18:02',
      dated: true,
      timeTip: undefined,
      headline: 'Deployment c1',
      name: 'Dec 4, 14:18:02. Updated. Deployment c1. Image 2.14.0 to 2.15.0. Labels 3.',
    });
  });

  it('copies the row as one line: the time and its zone, the words and the chips', () => {
    expect(faceOf(change, context)).toMatchObject({
      copy: 'Dec 4, 14:18:02 UTC \u00b7 Updated \u00b7 Deployment c1 \u00b7 Image 2.14.0 \u2192 2.15.0, Labels 3',
    });
  });

  it('leads a version with its headline and reads its detail after it', () => {
    const version = update('v1', '2026-12-04T14:26:11Z', {
      subject: undefined,
      title: 'Rollout finished',
      detail: 'Took 7 min',
      chips: [{ text: 'Updated 2 \u2192 3' }],
    });
    expect(faceOf(version, context)).toMatchObject({
      headline: 'Rollout finished',
      name: 'Dec 4, 14:26:11. Updated. Rollout finished. Took 7 min. Updated 2 to 3.',
    });
  });

  it('leaves out the detail when the rows are dense, since it is not drawn', () => {
    const version = update('v1', '2026-12-04T14:26:11Z', {
      subject: undefined,
      title: 'Rollout finished',
      detail: 'Took 7 min',
    });
    expect(faceOf(version, { ...context, dense: true })).toMatchObject({
      name: 'Dec 4, 14:26:11. Updated. Rollout finished.',
    });
  });

  it('reads at most three chips, then says how many it left out', () => {
    const many = update('c1', '2026-12-04T14:18:02Z', {
      chips: ['A 1', 'B 2', 'C 3', 'D 4', 'E 5'].map((text) => ({ text })),
    });
    expect(faceOf(many, context)).toMatchObject({
      name: 'Dec 4, 14:18:02. Updated. Deployment c1. A 1. B 2. C 3. and 2 more.',
    });
    expect(faceOf(many, context).copy).toContain('A 1, B 2, C 3 +2');
  });

  it('says the sign\u2019s word for every kind, with first seen in place of created for the first of the history', () => {
    const words = (kind: Extract<TimelineRow, { kind: 'change' }>['change']) =>
      faceOf(update('c', '2026-12-04T14:18:02Z', { change: kind }), context).name;
    expect(words('created')).toContain('. Created. ');
    expect(words('first-seen')).toContain('. First seen. ');
    expect(words('removed')).toContain('. Removed. ');
    expect(words('updated')).toContain('. Updated. ');
    expect(words('relationship')).toContain('. Relationship. ');
  });

  it('puts a change of unknown time at a tilde, keeps the span it must have happened in for the tip of the column, and says it first in the name', () => {
    const found = update('u1', undefined, {
      subject: { type: 'Worker', name: '\u2026-bz8lp' },
      between: { from: at('2026-12-06T22:40:00Z'), to: at('2026-12-07T08:50:00Z') },
      chips: [{ text: 'Restarts 1 \u2192 2' }],
    });
    expect(faceOf(found, context)).toMatchObject({
      clock: '~',
      dated: false,
      timeTip: 'Between Dec 6, 22:40 and Dec 7, 08:50',
      name: 'Time unknown. Updated. Worker \u2026-bz8lp. Found after a gap, between Dec 6, 22:40 and Dec 7, 08:50. Restarts 1 to 2.',
    });
    expect(faceOf(found, context).copy).toBe(
      'Time unknown \u00b7 Updated \u00b7 Worker \u2026-bz8lp \u00b7 Found after a gap, between Dec 6, 22:40 and Dec 7, 08:50. \u00b7 Restarts 1 \u2192 2',
    );
  });

  it('never invents the span of a change found after a gap when it is not given', () => {
    const found = update('u1', undefined);
    expect(faceOf(found, context)).toMatchObject({
      timeTip: 'Time unknown',
      name: expect.stringContaining('Found after a gap.'),
    });
  });

  it('writes the year of a time that is not in the reference year, and leaves it out of one that is', () => {
    expect(faceOf(change, { ...context, referenceYear: 2027 })).toMatchObject({
      name: expect.stringContaining('Dec 4, 2026, 14:18:02.'),
    });
    expect(faceOf(change, { ...context, referenceYear: 2026 })).toMatchObject({
      name: expect.stringContaining('Dec 4, 14:18:02.'),
    });
  });
});

describe('what a gap says', () => {
  it('draws how long it lasted, names it with how long and when in its one-line tip, and keeps why and what it means for its name', () => {
    const face = faceOf(gap('g', '2026-12-04T16:22:00Z', '2026-12-04T16:49:00Z'), context);
    expect(face).toMatchObject({
      kind: 'gap',
      clock: '16:22',
      title: '27 min',
      tip: 'Not observed \u00b7 27 min \u00b7 Dec 4, 16:22 \u2013 Dec 4, 16:49',
      name: 'Not observed from Dec 4, 16:22 to Dec 4, 16:49, 27 min. The connection was lost. Changes in this time are unknown, not absent.',
    });
  });

  it('always says in its name that changes in the time are unknown, not absent, whatever the caller\u2019s reason, and never in its tip, which is only a name', () => {
    for (const reason of ['', '   ', 'Omniview was closed', 'The connection was lost.', 'Why?']) {
      const face = faceOf(
        gap('g', '2026-12-04T16:22:00Z', '2026-12-04T16:49:00Z', reason),
        context,
      );
      expect(face.name, reason).toContain('Changes in this time are unknown, not absent.');
      expect(face.tip, reason).toBe(
        'Not observed \u00b7 27 min \u00b7 Dec 4, 16:22 \u2013 Dec 4, 16:49',
      );
    }
  });

  it('ends the caller\u2019s reason with a full stop when it has no mark of its own, and keeps the one it has, in its name', () => {
    expect(
      faceOf(
        gap('g', '2026-12-04T16:22:00Z', '2026-12-04T16:49:00Z', 'Omniview was closed'),
        context,
      ),
    ).toMatchObject({ name: expect.stringContaining('Omniview was closed. Changes') });
    expect(
      faceOf(gap('g', '2026-12-04T16:22:00Z', '2026-12-04T16:49:00Z', 'Why?'), context),
    ).toMatchObject({ name: expect.stringContaining('Why? Changes') });
  });

  it('writes the ends of a short gap to the second, so that they never read alike', () => {
    const face = faceOf(gap('g', '2026-12-04T16:22:10Z', '2026-12-04T16:22:50Z'), context);
    expect(face).toMatchObject({
      title: '40 s',
      tip: expect.stringContaining('Dec 4, 16:22:10 \u2013 Dec 4, 16:22:50'),
    });
  });

  it('is still a gap when its ends are not instants: it says why and that changes in it are unknown', () => {
    const odd: HistoryGap = {
      kind: 'gap',
      id: 'g',
      span: { from: 'x', to: 'y' },
      reason: 'The connection was lost.',
    };
    expect(faceOf(odd, context)).toMatchObject({
      clock: '?',
      title: 'Not observed',
      tip: 'Not observed',
      name: 'Not observed. The connection was lost. Changes in this time are unknown, not absent.',
    });
  });

  it('copies as one line', () => {
    expect(faceOf(gap('g', '2026-12-04T16:22:00Z', '2026-12-04T16:49:00Z'), context).copy).toBe(
      'Not observed \u00b7 27 min \u00b7 Dec 4, 16:22 to Dec 4, 16:49. The connection was lost. Changes in this time are unknown, not absent.',
    );
  });
});

describe('what the start of the history says', () => {
  const start: TimelineRow = {
    kind: 'start',
    id: 's',
    at: at('2026-11-23T11:40:05Z'),
    text: 'Older history was removed to keep 14 days.',
  };

  it('draws where the history begins, names it in its one-line tip, and keeps why and what it means for its name', () => {
    expect(faceOf(start, context)).toMatchObject({
      kind: 'start',
      clock: '11:40:05',
      title: 'History starts',
      tip: 'History starts Nov 23, 11:40:05',
      name: 'History starts Nov 23, 11:40:05. Older history was removed to keep 14 days. Nothing was recorded before this.',
    });
  });

  it('says it without a reason when the caller gives none', () => {
    expect(
      faceOf({ kind: 'start', id: 's', at: at('2026-11-23T11:40:05Z') }, context),
    ).toMatchObject({
      tip: 'History starts Nov 23, 11:40:05',
      name: 'History starts Nov 23, 11:40:05. Nothing was recorded before this.',
    });
  });
});

describe('the height of a row before it is measured', () => {
  /** The row entry of a one-row list: the header is the entry before it. */
  const entryOf = (row: TimelineRow) => buildTimeline([row], utc).entries[1];

  it('is more for a row with more lines, and less when dense; a change found after a gap draws no line of its own', () => {
    const plain = entryOf(update('a', '2026-12-04T14:18:02Z'));
    const detailed = entryOf(
      update('b', '2026-12-04T14:18:02Z', { detail: 'More', chips: [{ text: 'x' }] }),
    );
    const found = entryOf(update('c', undefined));
    expect(estimateSize(undefined, false)).toBe(28);
    expect(estimateSize(plain, false)).toBeLessThan(estimateSize(detailed, false));
    expect(estimateSize(found, false)).toBe(estimateSize(plain, false));
    expect(estimateSize(detailed, true)).toBeLessThan(estimateSize(detailed, false));
  });

  it('is taller for a gap than for a plain row', () => {
    expect(
      estimateSize(entryOf(gap('g', '2026-12-04T16:22:00Z', '2026-12-04T16:49:00Z')), false),
    ).toBeGreaterThan(estimateSize(entryOf(update('a', '2026-12-04T14:18:02Z')), false));
  });
});

describe('marking the ends of a comparison', () => {
  it('marks A, then B, then moves A', () => {
    let ends = nextCompare([undefined, undefined], 'x');
    expect(ends).toEqual(['x', undefined]);
    ends = nextCompare(ends, 'y');
    expect(ends).toEqual(['x', 'y']);
    ends = nextCompare(ends, 'z');
    expect(ends).toEqual(['z', 'y']);
  });

  it('takes a mark off a row that is pressed again, and fills the end that is free next', () => {
    expect(nextCompare(['x', 'y'], 'x')).toEqual([undefined, 'y']);
    expect(nextCompare(['x', 'y'], 'y')).toEqual(['x', undefined]);
    expect(nextCompare([undefined, 'y'], 'z')).toEqual(['z', 'y']);
  });
});
