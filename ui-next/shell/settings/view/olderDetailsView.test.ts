import type { GraphHistoryOlderDetails } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { ORDER, rowOf, whenText } from './olderDetailsView';

// A row of the older details is data before it is a drawing: the mark of each state, its names, its counts and its time. A state is never colour alone: each has its own glyph, and a removal that is not under way says so.

const MARCH = '1772366400000000';
const APRIL = '1775044800000000';

const type = (
  name: string,
  state: GraphHistoryOlderDetails['state'],
  rest: Partial<GraphHistoryOlderDetails> = {},
): GraphHistoryOlderDetails => ({
  type: `acme::${name}`,
  name,
  state,
  recorded: 'recorded',
  stopped: MARCH,
  decided: '',
  before: '',
  removed: 0,
  finished: '',
  compacted: false,
  also: [],
  previous: false,
  ...rest,
});

describe('rowOf', () => {
  it('gives each state its own glyph, and draws what needs a choice first', () => {
    const marks = ORDER.map(
      (state) => rowOf(state, [type('Widget', state, { before: MARCH })], []).mark.icon,
    );
    expect(marks).toEqual(['status-warning', 'loader-circle', 'circle-half', 'archive']);
    expect(new Set(marks).size).toBe(marks.length);
  });

  it('says of an awaiting row the time its details stopped being recorded from, and that nothing is removed until a choice', () => {
    const row = rowOf(
      'awaiting',
      [type('Widget', 'awaiting'), type('Sprocket', 'awaiting')],
      [{ visual: 'conn:acme/south', name: 'South' }],
    );
    expect(row.mark).toMatchObject({
      icon: 'status-warning',
      tone: 'warning',
      label: 'Awaiting choice',
      spin: false,
    });
    expect(row.mark.detail).toContain('Nothing is removed until you choose.');
    expect(row.names).toEqual(['Widget', 'Sprocket']);
    expect(row.shared).toEqual([{ visual: 'conn:acme/south', name: 'South' }]);
    expect(row.time?.text).toMatch(/Mar 1, 2026/);
    expect(row.removed).toBeUndefined();
    expect(row.unknown).toBe(false);
  });

  it('marks a type whose older details the host cannot tell of as not known, and never as none', () => {
    const { recorded: _unread, ...unknown } = type('Widget', 'awaiting', { stopped: '' });
    const row = rowOf('awaiting', [unknown], []);
    expect(row.unknown).toBe(true);
    expect(row.time).toBeUndefined();
    expect(row.mark.detail).toContain('Details recorded earlier');
  });

  it('draws a removal that is under way with a turning glyph and a bar, one that has not begun as waiting, and one that stopped as paused, with a glyph of its own and its reason', () => {
    const running = rowOf(
      'removing',
      [
        type('Widget', 'removing', { removed: 4200, before: MARCH }),
        type('Sprocket', 'removing', { removed: 800, before: MARCH }),
      ],
      [],
    );
    expect(running.mark).toMatchObject({
      icon: 'loader-circle',
      spin: true,
      label: 'Removing',
      word: 'Removing',
    });
    expect(running).toMatchObject({ bar: 'running', removed: 5000, failure: undefined });

    const waiting = rowOf('removing', [type('Widget', 'removing')], []);
    expect(waiting.mark).toMatchObject({
      icon: 'clock',
      label: 'Waiting',
      word: 'Waiting',
      spin: false,
    });
    expect(waiting).toMatchObject({ bar: 'paused', removed: undefined });

    const paused = rowOf(
      'removing',
      [type('Widget', 'removing', { removed: 5000, before: MARCH, failure: 'limit' })],
      [],
    );
    expect(paused.mark).toMatchObject({
      icon: 'pause',
      tone: 'warning',
      label: 'Paused',
      word: 'Paused',
      spin: false,
    });
    expect(paused.mark.detail).toContain('The history has no room to go on');
    expect(paused).toMatchObject({ bar: 'paused', failure: 'limit', removed: 5000 });
  });

  it('never draws a removal that stopped as the row that waits for a choice: its glyph is not the glyph of a choice, and each state has one word of its own', () => {
    const choice = rowOf('awaiting', [type('Widget', 'awaiting')], []).mark;
    const paused = rowOf(
      'removing',
      [type('Widget', 'removing', { removed: 1, before: MARCH, failure: 'timedOut' })],
      [],
    ).mark;
    expect(choice).toMatchObject({ icon: 'status-warning', word: 'Choose' });
    expect(paused.icon).not.toBe(choice.icon);
    const words = [
      choice.word,
      paused.word,
      rowOf('removing', [type('Widget', 'removing', { removed: 1, before: MARCH })], []).mark.word,
      rowOf('removed', [type('Widget', 'removed', { removed: 1, finished: APRIL })], []).mark.word,
      rowOf('kept', [type('Widget', 'kept', { decided: APRIL })], []).mark.word,
    ];
    expect(words).toEqual(['Choose', 'Paused', 'Removing', 'Removed', 'Kept']);
  });

  it('draws a removal that is done as half done until the history was compacted, and counts what was removed even when it is none', () => {
    const open = rowOf(
      'removed',
      [type('Widget', 'removed', { removed: 12, finished: APRIL })],
      [],
    );
    expect(open.mark).toMatchObject({ icon: 'circle-half', label: 'Removed' });
    expect(open).toMatchObject({ onDisk: true, removed: 12 });
    expect(open.mark.detail).toContain(
      'They may stay in the history’s files until it is compacted.',
    );

    const done = rowOf(
      'removed',
      [type('Widget', 'removed', { removed: 0, finished: APRIL, compacted: true })],
      [],
    );
    expect(done.mark.icon).toBe('status-success');
    expect(done).toMatchObject({ onDisk: false, removed: 0 });
    expect(done.mark.detail).toContain('gone from the history’s files too');
  });

  it('says of a kept row when it was chosen, and what already lost its details when a removal was stopped', () => {
    const whole = rowOf('kept', [type('Widget', 'kept', { decided: APRIL })], []);
    expect(whole.mark).toMatchObject({ icon: 'archive', label: 'Kept' });
    expect(whole.removed).toBeUndefined();
    expect(whole.mark.detail).toContain('They stay readable in the history.');

    const partial = rowOf(
      'kept',
      [
        type('Widget', 'kept', { decided: APRIL, removed: 4200 }),
        type('Sprocket', 'kept', { decided: APRIL, removed: 800 }),
      ],
      [],
    );
    expect(partial.removed).toBe(5000);
    expect(partial.mark.detail).toContain(
      '5,000 versions already lost their labels and details and stay removed.',
    );
  });

  it('marks the types that are in the history a connection used before', () => {
    expect(rowOf('awaiting', [type('Widget', 'awaiting', { previous: true })], []).earlier).toBe(
      true,
    );
    expect(rowOf('awaiting', [type('Widget', 'awaiting')], []).earlier).toBe(false);
  });
});

describe('whenText', () => {
  it('says nothing of an instant that is not one', () => {
    expect(whenText('')).toBe('');
    expect(whenText('soon')).toBe('');
    expect(whenText(APRIL)).toMatch(/Apr 1, 2026/);
  });
});
