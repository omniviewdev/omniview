import type { GraphHistoryConnectionClear } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { clearViewOf } from './clearView';

// What the line of a clearing draws, as data: the mark of each state, the count, the bar and the time, and whether the files may still hold what was deleted. The glyphs are the ones the older details' removal draws for the same states.

const MARCH = '1772366400000000'; // 2026-03-01 12:00 UTC.

const entry = (rest: Partial<GraphHistoryConnectionClear>): GraphHistoryConnectionClear => ({
  pluginID: 'acme',
  connection: 'east',
  state: 'idle',
  clearable: true,
  histories: 1,
  also: [],
  removed: 0,
  begun: false,
  finished: '',
  stoppable: false,
  stopping: false,
  compacted: false,
  gone: false,
  name: '',
  ...rest,
});

describe('clearViewOf', () => {
  it('draws nothing for a history that is neither being cleared nor was cleared', () => {
    expect(clearViewOf(entry({ state: 'idle' }))).toBeUndefined();
  });

  it('draws a clearing as the turning glyph with a running bar, and a count only once the host has deleted something', () => {
    const begun = clearViewOf(entry({ state: 'clearing', removed: 1500 }));
    expect(begun).toMatchObject({
      state: 'clearing',
      deleted: 1500,
      bar: 'running',
      failure: undefined,
      onDisk: false,
      time: undefined,
    });
    expect(begun?.mark).toMatchObject({
      icon: 'loader-circle',
      tone: 'info',
      spin: true,
      label: 'Clearing',
      word: 'Clearing',
    });
    expect(
      clearViewOf(entry({ state: 'clearing' }))?.deleted,
      'a count of none is not a count: the host does not know how many there are',
    ).toBeUndefined();
  });

  it('draws a clearing that stopped as the pause with a paused bar, and says why in the words of the failure', () => {
    const paused = clearViewOf(entry({ state: 'clearing', removed: 7, failure: 'unavailable' }));
    expect(paused).toMatchObject({ bar: 'paused', failure: 'unavailable', deleted: 7 });
    expect(paused?.mark).toMatchObject({
      icon: 'pause',
      tone: 'warning',
      spin: false,
      label: 'Paused',
      word: 'Paused',
    });
    expect(paused?.mark.detail).toContain(
      'The history is not available right now. The clearing goes on when it is.',
    );
    for (const [failure, words] of [
      ['limit', 'no room'],
      ['timedOut', 'took too long'],
      ['failed', 'A step failed'],
    ] as const) {
      expect(clearViewOf(entry({ state: 'clearing', failure }))?.mark.detail).toContain(words);
    }
  });

  it('draws a history that was cleared as half full while the files may hold what was deleted, and as done once it was compacted', () => {
    const onDisk = clearViewOf(entry({ state: 'cleared', removed: 1040, finished: MARCH }));
    expect(onDisk).toMatchObject({ state: 'cleared', deleted: 1040, bar: undefined, onDisk: true });
    expect(onDisk?.mark).toMatchObject({
      icon: 'circle-half',
      tone: 'success',
      label: 'Cleared, not compacted',
      word: 'Cleared',
    });
    expect(onDisk?.mark.detail).toMatch(
      /^On Mar 1, 2026.*, 1,040 records deleted from the history\.\nThey may stay in the history’s files until it is compacted\.$/,
    );
    expect(onDisk?.time?.tip).toBe('When the clearing ended.');

    const done = clearViewOf(
      entry({ state: 'cleared', removed: 1, finished: MARCH, compacted: true }),
    );
    expect(done).toMatchObject({ deleted: 1, onDisk: false });
    expect(done?.mark).toMatchObject({ icon: 'status-success', label: 'Cleared' });
    expect(done?.mark.detail).toContain(
      '1 record deleted from the history.\nThey are gone from the history’s files too.',
    );
  });

  it('draws a history that was cleared of nothing as a count of none, and says no time it was not given', () => {
    const view = clearViewOf(
      entry({ state: 'cleared', removed: 0, finished: '', compacted: true }),
    );
    expect(view?.deleted).toBe(0);
    expect(view?.time).toBeUndefined();
    expect(view?.mark.detail).toMatch(/^0 records deleted from the history\./);
  });

  it('offers a stop only to a clearing that says it may be stopped, and to no other state', () => {
    expect(
      clearViewOf(entry({ state: 'clearing', failure: 'failed', stoppable: true }))?.stoppable,
    ).toBe(true);
    expect(clearViewOf(entry({ state: 'clearing', failure: 'failed' }))?.stoppable).toBe(false);
    expect(clearViewOf(entry({ state: 'cleared', finished: MARCH }))?.stoppable).toBe(false);
    expect(clearViewOf(entry({ state: 'stopped', finished: MARCH }))?.stoppable).toBe(false);
  });

  it('draws a stop that waits to be delivered as the turning glyph with no bar, since it is no progress', () => {
    const stopping = clearViewOf(
      entry({ state: 'clearing', removed: 700, failure: 'unavailable', stopping: true }),
    );
    expect(stopping).toMatchObject({
      state: 'clearing',
      deleted: 700,
      bar: undefined,
      failure: 'unavailable',
    });
    expect(stopping?.mark).toMatchObject({
      icon: 'loader-circle',
      tone: 'info',
      spin: true,
      label: 'Stopping',
      word: 'Stopping',
    });
    expect(stopping?.mark.detail).toContain('The clearing is being stopped');
  });

  it('draws a clearing that was stopped as half full in the warning tone, with what it deleted, when it was stopped, and the compaction while the files may hold it', () => {
    const onDisk = clearViewOf(entry({ state: 'stopped', removed: 40, finished: MARCH }));
    expect(onDisk).toMatchObject({
      state: 'stopped',
      deleted: 40,
      bar: undefined,
      failure: undefined,
      stoppable: false,
      onDisk: true,
    });
    expect(onDisk?.mark).toMatchObject({
      icon: 'circle-half',
      tone: 'warning',
      spin: false,
      label: 'Partly cleared',
      word: 'Partly cleared',
    });
    expect(onDisk?.mark.detail).toMatch(
      /^On Mar 1, 2026.*, the clearing was stopped with 40 records deleted from the history\. What was left stays in the history\.\nWhat was deleted may stay in the history’s files until it is compacted\.$/,
    );
    expect(onDisk?.time?.tip).toBe('When the clearing was stopped.');

    const compacted = clearViewOf(
      entry({ state: 'stopped', removed: 1, finished: MARCH, compacted: true }),
    );
    expect(compacted?.onDisk).toBe(false);
    expect(compacted?.mark.detail).toContain('1 record deleted from the history');
    expect(compacted?.mark.detail).toContain('gone from the history’s files too');
    expect(
      clearViewOf(entry({ state: 'stopped', removed: 0, finished: MARCH }))?.deleted,
      'a stop before anything was deleted says none were',
    ).toBe(0);
  });

  it('says how many records a clearing deleted when the host ended it in a single step, as for one that took many', () => {
    // The first look at a clearing that took one step finds it already done, and a line that is a count of steps would have nothing to say.
    expect(clearViewOf(entry({ state: 'cleared', removed: 874, finished: MARCH }))).toMatchObject({
      state: 'cleared',
      deleted: 874,
    });
  });
});
