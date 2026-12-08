import { describe, expect, it } from 'vitest';
import { coverageResult, version } from '../testing';
import { HISTORY } from '../words';
import { defaultSelection, detailOf, instantOfEntry, rowsOf, spansOf, type HistoryRows } from './history';

// The versions of a resource as the History view lists them, and what one version says in full: rows are made from what the history returned and nothing else, so a removal, a return, a gap and a first version are each what they are.

const at = (n: number): string => `${String(n)}000000000000`;
const titles = (rows: HistoryRows['rows']): string[] => rows.map((row) => (row.kind === 'change' ? row.title : row.kind));

describe('the rows of the list of versions', () => {
  it('lists them newest first: the oldest as the first recorded, the others by what changed in them', () => {
    const list = [version(at(3), '', { labels: { app: 'checkout', tier: 'web' }, attributes: { phase: 'Running', restarts: 2 } }), version(at(2), at(3), { attributes: { phase: 'Running', restarts: 2 } }), version(at(1), at(2))];
    const { rows } = rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' });

    expect(titles(rows)).toEqual([HISTORY.changed, HISTORY.changed, HISTORY.firstRecorded]);
    expect(rows.map((row) => row.id)).toEqual([`v:${at(3)}`, `v:${at(2)}`, `v:${at(1)}`]);
  });

  it('leaves the word “Changed” off a changed version whose chips say what changed, and keeps the words of an event or of a version with no chips', () => {
    const list = [version(at(3), '', { labels: { app: 'checkout' }, attributes: { restarts: 2 } }), version(at(2), at(3), { labels: { app: 'checkout' }, attributes: { restarts: 1 } }), version(at(1), at(2), { labels: { app: 'checkout' }, attributes: { restarts: 1 } })];
    const rows = rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' }).rows.filter((row) => row.kind === 'change');

    expect(rows.map((row) => row.title)).toEqual([HISTORY.changed, HISTORY.changed, HISTORY.firstRecorded]);
    expect(rows[0]?.chips?.length).toBeGreaterThan(0);
    expect(rows[0]?.showTitle).toBe(false);
    expect(rows[1]?.chips).toBeUndefined();
    expect(rows[1]?.showTitle).toBeUndefined();
    expect(rows[2]?.showTitle).toBeUndefined();
  });

  it('draws a removal as a row of its own, and the version after it as back after it was removed', () => {
    const list = [version(at(5), ''), version(at(1), at(3), { endReason: 'removed' })];
    const { rows } = rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' });

    expect(titles(rows)).toEqual([HISTORY.returned, HISTORY.removed, HISTORY.firstRecorded]);
  });

  it('says a resource that is no longer listed is that, and not that it was removed', () => {
    const list = [version(at(1), at(3), { endReason: 'absent' })];

    expect(titles(rowsOf({ versions: list, complete: true, gaps: [], historyStart: '' }).rows)).toEqual([HISTORY.noLongerListed, HISTORY.firstRecorded]);
  });

  it('keeps a gap in line where it fell, and leaves the first version out of a list that has older ones to read', () => {
    const list = [version(at(5), ''), version(at(2), at(5))];
    const gap = { from: at(3), to: at(4) };

    expect(titles(rowsOf({ versions: list, complete: true, gaps: [gap], historyStart: '' }).rows)).toEqual([HISTORY.changed, 'gap', HISTORY.firstRecorded]);
    expect(titles(rowsOf({ versions: list, complete: false, gaps: [gap], historyStart: '' }).rows)).not.toContain(HISTORY.firstRecorded);
  });

  it('leaves out a gap that ended before the resource was first seen, and keeps the one its first version was found after', () => {
    const early = { from: at(1), to: at(2) };
    const before = [version(at(5), '')];
    expect(titles(rowsOf({ versions: before, complete: true, gaps: [early], historyStart: '' }).rows)).toEqual([HISTORY.firstRecorded]);

    const found = [version(at(5), '', { fromGap: at(3) })];
    expect(titles(rowsOf({ versions: found, complete: true, gaps: [early, { from: at(3), to: at(5) }], historyStart: '' }).rows)).toEqual([HISTORY.firstRecorded, 'gap']);
  });

  it('leaves out a gap that began after the resource was removed, and keeps the one the removal was found in', () => {
    const removed = [version(at(1), at(3), { endReason: 'removed' })];
    const after = { from: at(4), to: at(5) };
    const around = { from: at(2), to: at(4) };

    expect(titles(rowsOf({ versions: removed, complete: true, gaps: [after, around], historyStart: '' }).rows)).toEqual(['gap', HISTORY.removed, HISTORY.firstRecorded]);
  });

  it('ends a complete list with the start of the history, and not a list that has more to read', () => {
    const list = [version(at(2), '')];

    expect(rowsOf({ versions: list, complete: true, gaps: [], historyStart: at(1) }).rows.at(-1)).toMatchObject({ kind: 'start' });
    expect(rowsOf({ versions: list, complete: false, gaps: [], historyStart: at(1) }).rows.some((row) => row.kind === 'start')).toBe(false);
  });

  it('reads the gaps of every population a coverage read names', () => {
    const populations = [
      { population: { environment: 'env', type: 'widgets', scope: '' }, firstObserved: at(0), observedSince: '', gaps: [{ from: at(1), to: at(2) }] },
      { population: { environment: 'env', type: 'sprockets', scope: '' }, firstObserved: at(0), observedSince: '', gaps: [] },
    ];

    expect(spansOf(coverageResult(populations))).toEqual([{ from: at(1), to: at(2) }]);
  });
});

describe('what one version says', () => {
  const NEWEST = version(at(3), '');
  const OLDER = version(at(1), at(3));

  it('selects the version that is current when no time is asked, the one that was current at the time asked, and the newest row of a resource that is gone', () => {
    const live = rowsOf({ versions: [NEWEST, OLDER], complete: true, gaps: [], historyStart: '' });

    expect(defaultSelection(live, [NEWEST, OLDER], undefined)).toBe(`v:${at(3)}`);
    expect(defaultSelection(live, [NEWEST, OLDER], at(2))).toBe(`v:${at(1)}`);

    const gone = [version(at(1), at(3), { endReason: 'removed' })];
    expect(defaultSelection(rowsOf({ versions: gone, complete: true, gaps: [], historyStart: '' }), gone, undefined)).toBe(`r:${at(3)}`);
  });

  it('compares it with the version before it, and says that the first has none and that an older one has not been read', () => {
    const complete = rowsOf({ versions: [NEWEST, OLDER], complete: true, gaps: [], historyStart: '' });
    const partial = rowsOf({ versions: [NEWEST, OLDER], complete: false, gaps: [], historyStart: '' });

    expect(detailOf(complete.entries.get(`v:${at(3)}`)!, 'recorded').compare.kind).toBe('diff');
    expect(detailOf(complete.entries.get(`v:${at(1)}`)!, 'recorded').compare.kind).toBe('first');
    expect(detailOf(partial.entries.get(`v:${at(1)}`)!, 'recorded').compare.kind).toBe('unread');
  });

  it('compares nothing of a kind that records only identity and relationships', () => {
    const list = rowsOf({ versions: [NEWEST, OLDER], complete: true, gaps: [], historyStart: '' });

    expect(detailOf(list.entries.get(`v:${at(3)}`)!, 'sensitive').compare).toEqual({ kind: 'sensitive' });
  });

  it('draws the stretch a version found after a gap lies in, and no time, on the end of a comparison', () => {
    const before = version(at(1), at(3));
    const after = version(at(5), '', { fromGap: at(4), attributes: { phase: 'Running', restarts: 3 } });
    const list = rowsOf({ versions: [after, before], complete: true, gaps: [], historyStart: '' });
    const { compare } = detailOf(list.entries.get(`v:${at(5)}`)!, 'recorded');

    expect(compare).toMatchObject({ kind: 'diff', before: { label: HISTORY.earlierVersion, at: at(1) }, after: { label: HISTORY.thisVersion, between: { from: at(4), to: at(5) } } });
    expect(compare.kind === 'diff' ? compare.after.at : 'not a comparison').toBeUndefined();
  });

  it('compares a label whose value is withheld by its name alone: said as recorded by name only, never as empty or unchanged', () => {
    const before = version(at(1), at(2), { labels: { app: 'checkout' }, withheldLabels: ['owner'] });
    const after = version(at(2), '', { labels: { app: 'checkout' }, withheldLabels: ['owner', 'team'] });
    const list = rowsOf({ versions: [after, before], complete: true, gaps: [], historyStart: '' });
    const { compare } = detailOf(list.entries.get(`v:${at(2)}`)!, 'recorded');

    expect(compare.kind).toBe('diff');
    const labels = compare.kind === 'diff' ? compare.groups.find((group) => group.id === 'labels') : undefined;
    expect(JSON.stringify(labels?.rows)).toContain(HISTORY.byNameOnly);
    expect(JSON.stringify(labels?.rows)).toContain('team');
    expect(labels?.counts?.added).toBe(1);
  });

  it('shows the graph at the time a version began, and just before a removal', () => {
    const list = rowsOf({ versions: [version(at(5), ''), version(at(1), at(3), { endReason: 'removed' })], complete: true, gaps: [], historyStart: '' });

    expect(instantOfEntry(list.entries.get(`v:${at(5)}`)!)).toBe(at(5));
    expect(instantOfEntry(list.entries.get(`r:${at(3)}`)!)).toBe(String(BigInt(at(3)) - 1n));
  });
});
