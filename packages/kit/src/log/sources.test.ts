import { describe, expect, it, vi } from 'vitest';
import { LogSources, SOURCE_HUES } from './sources';
import type { LogFeedDimension, LogFeedSource, LogFeedSourceState } from './types';

// The sources a log view has heard of (L2): the ones lines name and the ones the feed lists. A source has a tag: its id, its full label, what the Source column says of it (`text`) and its hue. The
// view tells sources apart only when there is more than one, and an unnamed line (`source: ''`) is no source.

describe('the hues of the series', () => {
  // Owner decision D9 (LOGS-MS): the hues that double as status roles come last. The mock's own order (shell-panel.js SRC_COLORS: blue, green, amber, purple, cyan, red, gray) gave a source the colour of
  // success, of a warning and of an error as its second, third and sixth hue: a mock erratum, changed on purpose.
  it('are the seven hues of the mock, in the order owner decision D9 gave them: the hues that double as status roles last', () => {
    expect(SOURCE_HUES).toEqual(['blue', 'purple', 'cyan', 'green', 'amber', 'red', 'gray']);
  });
});

describe('the sources lines name', () => {
  it('count none while no line has named one, and a line that names none is no source', () => {
    const sources = new LogSources();
    expect(sources.count).toBe(0);
    sources.note('');
    expect(sources.count).toBe(0);
    expect(sources.tag('')).toBeUndefined();
  });

  it('are numbered in the order they first spoke: each takes the next hue of the series, the label is the id until the feed says another', () => {
    const sources = new LogSources();
    sources.note('svc/app');
    sources.note('svc/sidecar');
    expect(sources.count).toBe(2);
    expect(sources.tag('svc/app')).toEqual({
      id: 'svc/app',
      label: 'svc/app',
      text: 'svc/app',
      hue: 'blue',
    });
    expect(sources.tag('svc/sidecar')).toEqual({
      id: 'svc/sidecar',
      label: 'svc/sidecar',
      text: 'svc/sidecar',
      hue: 'purple',
    });
  });

  it('keep the hue of their first place when they speak again, in any order', () => {
    const sources = new LogSources();
    for (const id of ['a', 'b', 'a', 'b', 'b', 'a']) {
      sources.note(id);
    }

    expect(sources.tag('a')?.hue).toBe('blue');
    expect(sources.tag('b')?.hue).toBe('purple');
    expect(sources.count).toBe(2);
  });

  it('give the same tag object for a source for as long as it is the same: a row compares it by identity', () => {
    const sources = new LogSources();
    sources.note('a');
    const first = sources.tag('a');
    sources.note('a');
    sources.note('b');
    expect(sources.tag('a')).toBe(first);
  });

  it('start the series again after the seventh: the eighth source takes the hue least used, which is the first of the series (ties go in the order of the series), and every one has a name that is text', () => {
    const sources = new LogSources();
    const ids = Array.from({ length: 9 }, (_, index) => `source-${String(index)}`);
    ids.forEach((id) => {
      sources.note(id);
    });
    expect(ids.map((id) => sources.tag(id)?.hue)).toEqual([...SOURCE_HUES, 'blue', 'purple']);
    expect(ids.every((id) => sources.tag(id)?.label === id)).toBe(true);
  });
});

describe('the sources the feed lists', () => {
  it('are heard of before they speak: they count, in the order the feed lists them, each with the next hue', () => {
    const sources = new LogSources();
    expect(sources.learn([{ id: 'x' }, { id: 'y', label: 'Why' }])).toBe(true);
    expect(sources.count).toBe(2);
    expect(sources.tag('x')).toEqual({ id: 'x', label: 'x', text: 'x', hue: 'blue' });
    expect(sources.tag('y')).toEqual({ id: 'y', label: 'Why', text: 'Why', hue: 'purple' });
  });

  it("give a source a label it did not have, and change nothing else: only that source's tag is a new object", () => {
    const sources = new LogSources();
    sources.note('a');
    sources.note('b');
    const a = sources.tag('a');
    const b = sources.tag('b');
    expect(sources.learn([{ id: 'a' }, { id: 'b', label: 'worker' }])).toBe(true);
    expect(sources.tag('a')).toBe(a);
    expect(sources.tag('b')).not.toBe(b);
    expect(sources.tag('b')).toEqual({ id: 'b', label: 'worker', text: 'worker', hue: 'purple' });
  });

  it('keep the hue a source had when its line came before its listing', () => {
    const sources = new LogSources();
    sources.note('late');
    sources.learn([{ id: 'early' }, { id: 'late', label: 'Late' }]);
    expect(sources.tag('late')?.hue).toBe('blue');
    expect(sources.tag('early')?.hue).toBe('purple');
  });

  it('say nothing changed for the same list again, a list that is not there, and a list that says what is known', () => {
    const sources = new LogSources();
    const list = [{ id: 'a', label: 'Alpha' }, { id: 'b' }];
    expect(sources.learn(list)).toBe(true);
    expect(sources.learn(list)).toBe(false);
    expect(sources.learn(undefined)).toBe(false);
    expect(sources.learn([{ id: 'a', label: 'Alpha' }, { id: 'b' }])).toBe(false);
  });

  it("follow the latest listing for a name: a later listing without a label, or with an empty one, gives the id again (the rows of the log and the card of the host say the same, each from the listing it has), and only that source's tag is a new object", () => {
    const sources = new LogSources();
    sources.learn([
      { id: 'a', label: 'Alpha' },
      { id: 'b', label: 'Beta' },
    ]);
    const b = sources.tag('b');
    expect(sources.learn([{ id: 'a' }, { id: 'b', label: 'Beta' }])).toBe(true);
    expect(sources.tag('a')).toEqual({ id: 'a', label: 'a', text: 'a', hue: 'blue' });
    expect(sources.tag('b')).toBe(b);
    expect(
      sources.learn([
        { id: 'a', label: '' },
        { id: 'b', label: 'Beta' },
      ]),
    ).toBe(false);
    expect(sources.tag('a')?.label).toBe('a');
    expect(
      sources.learn([
        { id: 'a', label: 'Alpha again' },
        { id: 'b', label: 'Beta' },
      ]),
    ).toBe(true);
    expect(sources.tag('a')?.label).toBe('Alpha again');
  });

  it('keep the last name of a source the feed no longer lists: its lines are still in the log', () => {
    const sources = new LogSources();
    sources.learn([{ id: 'a', label: 'Alpha' }, { id: 'b' }]);
    expect(sources.learn([{ id: 'b' }])).toBe(false);
    expect(sources.tag('a')?.label).toBe('Alpha');
    expect(sources.count).toBe(2);
  });

  it('do not count a source that names no id', () => {
    const sources = new LogSources();
    expect(sources.learn([{ id: '' }, { id: 'a' }])).toBe(true);
    expect(sources.count).toBe(1);
  });

  it('count each source once, whether the feed or a line named it first', () => {
    const sources = new LogSources();
    sources.note('a');
    sources.learn([{ id: 'a' }, { id: 'b' }]);
    sources.note('b');
    expect(sources.count).toBe(2);
  });
});

describe('the sources the feed says are only available (LOGS-MS review finding 1)', () => {
  // A catalog lists sources that nobody selected: `available`. Nothing of them is streamed, so they are not sources of this log: they do not make the Source column, they do not start the 150 ms hold, and they do not
  // take a hue from the sources that are streamed. A source is heard of when its state is any other, or when a line names it. A feed that says nothing of states follows what it lists.
  const WORKER: LogFeedDimension = { key: 'worker', label: 'Worker' };
  const worker = (index: number, state: LogFeedSourceState): LogFeedSource => ({
    id: `worker${String(index)}`,
    labels: { worker: `worker${String(index)}` },
    state,
  });

  it('are not counted: a source is heard of when its state moves on or a line names it, and not before', () => {
    const sources = new LogSources();
    sources.learn([
      { id: 'a', state: 'streaming' },
      { id: 'b', state: 'available' },
      { id: 'c', state: 'available' },
    ]);
    expect(sources.count).toBe(1);
    expect(sources.tag('b')).toBeUndefined();
    sources.learn([
      { id: 'a', state: 'streaming' },
      { id: 'b', state: 'connecting' },
      { id: 'c', state: 'available' },
    ]);
    expect(sources.count).toBe(2);
    sources.note('c');
    expect(sources.count).toBe(3);
  });

  it.each([
    'waiting',
    'pending',
    'connecting',
    'streaming',
    'reconnecting',
    'ended',
    'failed',
    'removed',
  ] as const)('count a source that is %s: it was selected, whatever it delivers now', (state) => {
    const sources = new LogSources();
    sources.learn([
      { id: 'a', state: 'streaming' },
      { id: 'b', state },
    ]);
    expect(sources.count).toBe(2);
  });

  it('keep a source they have heard of when it goes back to available: its lines are in the log', () => {
    const sources = new LogSources();
    sources.learn([
      { id: 'a', state: 'streaming' },
      { id: 'b', state: 'streaming' },
    ]);
    sources.learn([
      { id: 'a', state: 'streaming' },
      { id: 'b', state: 'available' },
    ]);
    expect(sources.count).toBe(2);
  });

  it('give a source that a line names the label and the values the listing gave it while it was available', () => {
    const sources = new LogSources();
    const group: LogFeedDimension = { key: 'group', label: 'Group' };
    sources.learn(
      [
        { id: 'a', state: 'streaming', label: 'Ay', labels: { group: 'g0' } },
        { id: 'b', state: 'available', label: 'Bee', labels: { group: 'g1' } },
      ],
      [group],
    );
    sources.note('a');
    sources.note('b');
    expect(sources.tag('b')).toEqual({ id: 'b', label: 'Bee', text: 'g1', hue: 'purple' });
  });

  it('do not take a hue: of eight workers that are listed, the two that stream are told apart', () => {
    const sources = new LogSources();
    const workers = Array.from({ length: 8 }, (_, index) =>
      worker(index + 1, index === 0 || index === 7 ? 'streaming' : 'available'),
    );
    sources.learn(workers, [WORKER]);
    sources.note('worker1');
    sources.note('worker8');
    expect([sources.tag('worker1')?.hue, sources.tag('worker8')?.hue]).toEqual(['blue', 'purple']);
  });

  it('are the same to a feed that says nothing of states: what it lists is followed, and has its hue when it is listed', () => {
    const sources = new LogSources();
    sources.learn([{ id: 'a' }, { id: 'b' }]);
    expect(sources.count).toBe(2);
    expect([sources.tag('a')?.hue, sources.tag('b')?.hue]).toEqual(['blue', 'purple']);
  });
});

describe('the hue of a value that is listed with a state (LOGS-MS review finding 1)', () => {
  const WORKER: LogFeedDimension = { key: 'worker', label: 'Worker' };
  const streaming = (id: string): LogFeedSource => ({
    id,
    labels: { worker: id },
    state: 'streaming',
  });

  it('is given when the first source of the value delivers a line, in the order the values speak, and not when it is listed: a source that has said nothing takes none', () => {
    const sources = new LogSources();
    const list = ['p1', 'p2', 'p3'].map(streaming);
    sources.learn(list, [WORKER]);
    expect(sources.count).toBe(3);
    expect(sources.tag('p1')).toBeUndefined();
    sources.note('p3');
    sources.note('p1');
    expect([sources.tag('p3')?.hue, sources.tag('p1')?.hue]).toEqual(['blue', 'purple']);
    expect(sources.tag('p2')).toBeUndefined();
    sources.note('p2');
    expect(sources.tag('p2')?.hue).toBe('cyan');
  });

  it('does not use up the series: eight sources that wait for a slot leave the first hues to the two that stream, whatever their place in the listing', () => {
    const sources = new LogSources();
    const list: LogFeedSource[] = Array.from({ length: 10 }, (_, index) => ({
      id: `p${String(index)}`,
      labels: { worker: `p${String(index)}` },
      state: index >= 8 ? 'streaming' : 'waiting',
    }));
    sources.learn(list, [WORKER]);
    sources.note('p8');
    sources.note('p9');
    expect([sources.tag('p8')?.hue, sources.tag('p9')?.hue]).toEqual(['blue', 'purple']);
  });

  it('is the same hue for the second source of a value that has one already', () => {
    const sources = new LogSources();
    const group: LogFeedDimension = { key: 'group', label: 'Group' };
    const list: LogFeedSource[] = [
      { id: 'g0/app', labels: { group: 'g0' }, state: 'streaming' },
      { id: 'g0/sidecar', labels: { group: 'g0' }, state: 'streaming' },
      { id: 'g1/app', labels: { group: 'g1' }, state: 'streaming' },
    ];
    sources.learn(list, [group]);
    sources.note('g1/app');
    sources.note('g0/sidecar');
    sources.note('g0/app');
    expect(list.map((source) => sources.tag(source.id)?.hue)).toEqual(['purple', 'purple', 'blue']);
  });
});

describe('the sources the reader hides', () => {
  // The host names them by id and the view asks by interned index (an entry carries it): the mask answers for the sources heard of now, and for one heard of after it was hidden.
  it('are named by id: the mask answers by interned index, for a source heard of now and one heard of later', () => {
    const sources = new LogSources();
    sources.note('a');
    sources.note('b');
    expect(sources.setHidden(new Set(['b', 'later']))).toBe(true);
    expect(sources.hidden.count).toBe(2);
    expect([sources.hidden.has(0), sources.hidden.has(1)]).toEqual([false, true]);
    sources.note('later');
    sources.note('other');
    expect([sources.hidden.has(2), sources.hidden.has(3)]).toEqual([true, false]);
  });

  it('hide a source the feed listed as they hide one a line named', () => {
    const sources = new LogSources();
    sources.setHidden(new Set(['b']));
    sources.learn([{ id: 'a' }, { id: 'b' }]);
    expect([sources.hidden.has(0), sources.hidden.has(1)]).toEqual([false, true]);
  });

  it('say nothing changed for the same ids again, and show every source when none is named', () => {
    const sources = new LogSources();
    sources.note('a');
    sources.note('b');
    expect(sources.setHidden(new Set(['a']))).toBe(true);
    expect(sources.setHidden(new Set(['a']))).toBe(false);
    expect(sources.setHidden(new Set(['b']))).toBe(true);
    expect([sources.hidden.has(0), sources.hidden.has(1)]).toEqual([false, true]);
    expect(sources.setHidden(new Set())).toBe(true);
    expect(sources.hidden.count).toBe(0);
    expect([sources.hidden.has(0), sources.hidden.has(1)]).toEqual([false, false]);
  });

  it('hide no source that names no id', () => {
    const sources = new LogSources();
    sources.note('');
    sources.note('a');
    sources.setHidden(new Set(['']));
    expect(sources.hidden.has(0)).toBe(false);
  });
});

// The hue and the words of a source in a log that follows many (LOGS-MS 4.4, owner decision D9). A feed says which keys its sources vary by (`dimensions`, in order) and gives each source its values (`labels`). The hue goes
// by the first dimension that varies across the sources the view has heard of, one hue to a value, so that the sources of one place share it; the column says the values of the dimensions that vary, and the tip, the copy and
// the marker say the full label. The words of these tests are neutral: a `group` is a place a service runs in, a `part` one of its processes.
describe('the dimensions of the sources (LOGS-MS D9)', () => {
  const GROUP: LogFeedDimension = { key: 'group', label: 'Group' };
  const PART: LogFeedDimension = { key: 'part', label: 'Part' };
  /** A source of a service that runs in several places: the group says which place, the part which process; its full label says both, in words of its own. */
  const member = (
    group: string,
    part: string,
    extra: Readonly<Record<string, string>> = {},
  ): LogFeedSource => ({
    id: `${group}/${part}`,
    label: `${group} (${part})`,
    labels: { group, part, ...extra },
  });
  const hues = (sources: LogSources, list: readonly LogFeedSource[]) =>
    list.map((source) => sources.tag(source.id)?.hue);
  const texts = (sources: LogSources, list: readonly LogFeedSource[]) =>
    list.map((source) => sources.tag(source.id)?.text);

  describe('the hue', () => {
    it.each([2, 3, 4, 5, 6, 7])(
      'tells %i values of the first dimension that varies apart: each has a hue of its own, taken in the order of the series, and the two sources of a value share it',
      (count) => {
        const sources = new LogSources();
        const list = Array.from({ length: count }, (_, index) => [
          member(`g${String(index)}`, 'app'),
          member(`g${String(index)}`, 'sidecar'),
        ]).flat();
        sources.learn(list, [GROUP, PART]);
        expect(hues(sources, list)).toEqual(
          SOURCE_HUES.slice(0, count).flatMap((hue) => [hue, hue]),
        );
      },
    );

    it('gives the sources of one value the hue of the value, and goes by the first dimension that varies and not by the ones after it', () => {
      const sources = new LogSources();
      const list = [
        member('g0', 'app'),
        member('g0', 'sidecar'),
        member('g1', 'app'),
        member('g1', 'sidecar'),
      ];
      sources.learn(list, [GROUP, PART]);
      expect(hues(sources, list)).toEqual(['blue', 'blue', 'purple', 'purple']);
    });

    it('goes by the next dimension when the first does not vary: one group of two parts has a hue for each part', () => {
      const sources = new LogSources();
      const list = [member('g0', 'app'), member('g0', 'sidecar')];
      sources.learn(list, [GROUP, PART]);
      expect(hues(sources, list)).toEqual(['blue', 'purple']);
      expect(texts(sources, list)).toEqual(['app', 'sidecar']);
    });

    it('keeps the hue of a value while others come and go: a new value takes a hue no value the view has heard of has, and a value that comes back has the hue it had', () => {
      const sources = new LogSources();
      sources.learn([member('g0', 'app'), member('g1', 'app'), member('g2', 'app')], [GROUP, PART]);
      expect(
        hues(sources, [member('g0', 'app'), member('g1', 'app'), member('g2', 'app')]),
      ).toEqual(['blue', 'purple', 'cyan']);
      // g1 is not listed any more and g3 is: g3 does not take g1's hue (g1 may come back), and g0 and g2 keep theirs.
      sources.learn([member('g0', 'app'), member('g2', 'app'), member('g3', 'app')], [GROUP, PART]);
      expect(
        hues(sources, [member('g0', 'app'), member('g2', 'app'), member('g3', 'app')]),
      ).toEqual(['blue', 'cyan', 'green']);
      // g1 is back: it has its hue again, and the four differ.
      const all = [
        member('g0', 'app'),
        member('g1', 'app'),
        member('g2', 'app'),
        member('g3', 'app'),
      ];
      sources.learn(all, [GROUP, PART]);
      expect(hues(sources, all)).toEqual(['blue', 'purple', 'cyan', 'green']);
    });

    it('gives the eighth value, and each one after it, the hue least used: the series again, ties in its order', () => {
      const sources = new LogSources();
      const list = Array.from({ length: 15 }, (_, index) => [
        member(`g${String(index)}`, 'app'),
        member(`g${String(index)}`, 'sidecar'),
      ]).flat();
      sources.learn(list, [GROUP, PART]);
      expect(hues(sources, list)).toEqual(
        [...SOURCE_HUES, ...SOURCE_HUES, 'blue'].flatMap((hue) => [hue, hue]),
      );
    });

    it('gives each source a hue of its own when the sources carry no labels: the id is the value', () => {
      const sources = new LogSources();
      sources.learn([{ id: 'a' }, { id: 'b' }, { id: 'c' }], [GROUP, PART]);
      expect(['a', 'b', 'c'].map((id) => sources.tag(id)?.hue)).toEqual(['blue', 'purple', 'cyan']);
    });

    it('does the same when the sources carry labels and no dimension varies: two sources with the same values are told apart by their ids', () => {
      const sources = new LogSources();
      const list: LogFeedSource[] = [
        { id: 'one', labels: { group: 'g0', part: 'app' } },
        { id: 'two', labels: { group: 'g0', part: 'app' } },
      ];
      sources.learn(list, [GROUP, PART]);
      expect(hues(sources, list)).toEqual(['blue', 'purple']);
      expect(texts(sources, list)).toEqual(['one', 'two']);
    });

    it('gives a source that has no value for the dimension a hue of its own and says its label, among sources that have one', () => {
      const sources = new LogSources();
      const list = [
        member('g0', 'app'),
        member('g1', 'app'),
        { id: 'extra', label: 'the odd one out' },
      ];
      sources.learn(list, [GROUP, PART]);
      expect(hues(sources, list)).toEqual(['blue', 'purple', 'cyan']);
      expect(texts(sources, list)).toEqual(['g0', 'g1', 'the odd one out']);
    });

    it('moves a source to the hue of its new value when the feed changes the value, and leaves the hues of the others', () => {
      const sources = new LogSources();
      sources.learn([member('g0', 'app'), member('g1', 'app'), member('g2', 'app')], [GROUP, PART]);
      const moved: LogFeedSource = {
        id: 'g1/app',
        label: 'g1 (app)',
        labels: { group: 'g2', part: 'app' },
      };
      sources.learn([member('g0', 'app'), moved, member('g2', 'app')], [GROUP, PART]);
      expect(hues(sources, [member('g0', 'app'), moved, member('g2', 'app')])).toEqual([
        'blue',
        'cyan',
        'cyan',
      ]);
    });
  });

  describe('the order of the dimensions', () => {
    const list = [member('g0', 'app'), member('g0', 'sidecar'), member('g1', 'app')];

    it('is the order the feed declares: the first that varies gives the hue, and comes first in the words', () => {
      const sources = new LogSources();
      sources.learn(list, [PART, GROUP]);
      expect(hues(sources, list)).toEqual(['blue', 'purple', 'blue']);
      expect(texts(sources, list)).toEqual(['app · g0', 'sidecar · g0', 'app · g1']);
    });

    it("is the key order of the first source's labels when the feed declares none", () => {
      const sources = new LogSources();
      sources.learn(list);
      expect(hues(sources, list)).toEqual(['blue', 'blue', 'purple']);
      expect(texts(sources, list)).toEqual(['g0 · app', 'g0 · sidecar', 'g1 · app']);
    });

    it('goes on with the keys that only a later source has, after the keys of the first, when the feed declares none', () => {
      const sources = new LogSources();
      const first: LogFeedSource = { id: 'p', labels: { group: 'g0' } };
      const second: LogFeedSource = { id: 'q', labels: { group: 'g0', zone: 'z1' } };
      const third: LogFeedSource = { id: 'r', labels: { group: 'g0', zone: 'z2' } };
      sources.learn([first, second, third]);
      // `group` is the same everywhere and is not said; `zone` varies.
      expect(texts(sources, [first, second, third])).toEqual(['p', 'z1', 'z2']);
    });

    it('is told only for the dimensions the feed declares: a key it does not declare varies, and is not said', () => {
      const sources = new LogSources();
      const placed = [member('g0', 'app', { host: 'h0' }), member('g1', 'app', { host: 'h1' })];
      sources.learn(placed, [GROUP]);
      expect(texts(sources, placed)).toEqual(['g0', 'g1']);
    });

    it("follows a change of the declared dimensions that comes with the same listing: it is the feed's word as it stands", () => {
      const sources = new LogSources();
      sources.learn(list, [GROUP, PART]);
      expect(texts(sources, list)).toEqual(['g0 · app', 'g0 · sidecar', 'g1 · app']);
      expect(sources.learn(list, [PART, GROUP])).toBe(true);
      expect(texts(sources, list)).toEqual(['app · g0', 'sidecar · g0', 'app · g1']);
      expect(sources.learn(list, [PART, GROUP])).toBe(false);
    });
  });

  describe('what the column says', () => {
    it('is the values of the dimensions that vary, in the order of the dimensions, joined with a dot between spaces; the full label stays apart for the tip and the copy', () => {
      const sources = new LogSources();
      const placed = [
        member('g0', 'app', { host: 'h1' }),
        member('g0', 'sidecar', { host: 'h1' }),
        member('g1', 'app', { host: 'h1' }),
      ];
      sources.learn(placed, [GROUP, PART, { key: 'host', label: 'Host' }]);
      // `host` is the same for every source: it tells none apart and is not said.
      expect(texts(sources, placed)).toEqual(['g0 · app', 'g0 · sidecar', 'g1 · app']);
      expect(placed.map((source) => sources.tag(source.id)?.label)).toEqual([
        'g0 (app)',
        'g0 (sidecar)',
        'g1 (app)',
      ]);
    });

    // Rewritten for the first real run of LOGS-MS (evidence 24-ux-source-column-truncation): this test said that a value is said whole, whatever a plugin's naming looks like. It was said whole and a cell that is too narrow cut it
    // in the middle, which kept the start the names of one set share and lost the only word that tells them apart. The column leaves out what every known value of the dimension starts with (the describe below).
    it('says a value without the start that every known value of its dimension has, cut back to a whole word: the names of the instances of one set differ in their last word, and that is what the column says', () => {
      const sources = new LogSources();
      const placed = [
        member('orders-7d8c6f49b-f8q4m', 'app'),
        member('orders-7d8c6f49b-x2k9z', 'app'),
      ];
      sources.learn(placed, [GROUP, PART]);
      expect(texts(sources, placed)).toEqual(['f8q4m', 'x2k9z']);
      // The label is what it was: the tip and the copy say the whole name.
      expect(placed.map((source) => sources.tag(source.id)?.label)).toEqual([
        'orders-7d8c6f49b-f8q4m (app)',
        'orders-7d8c6f49b-x2k9z (app)',
      ]);
    });

    it('leaves out a value the source does not have, and says the full label for a source that has none of the dimensions that vary', () => {
      const sources = new LogSources();
      const partial: LogFeedSource = {
        id: 'partial',
        label: 'partial label',
        labels: { part: 'app' },
      };
      const bare: LogFeedSource = { id: 'bare' };
      const placed = [member('g0', 'app'), member('g1', 'sidecar'), partial, bare];
      sources.learn(placed, [GROUP, PART]);
      expect(texts(sources, placed)).toEqual(['g0 · app', 'g1 · sidecar', 'app', 'bare']);
    });
  });

  // The first real run of LOGS-MS (evidence 24-ux-source-column-truncation): the sources of a set of instances are named `web-7b56c9d8f4-abcde · sidecar`, and a cell that was cut in the middle kept `web-7b56…` and lost
  // `abcde`, the only word that told the rows apart. For each dimension that varies the column leaves out the longest prefix that every known value of it shares, cut back to just after its last separator (`-`, `_`, `.`,
  // `/` or `:`) so that a word is never split, and further back, one separator at a time, until every value keeps four characters at least: `worker-1` and `worker-2` would say `1` and `2`, which tells a reader nothing. Nothing is left out when two
  // values are not known or no cut does that; the label stays whole for the tip, the copy and the export.
  describe('what the column leaves out: the start that every known value of a dimension has', () => {
    const INSTANCE: LogFeedDimension = { key: 'instance', label: 'Instance' };
    /** A source of a set of instances: the instance is a name that starts as its siblings' do, the part is one of its processes; its label says both. */
    const instance = (name: string, part: string, state?: LogFeedSourceState): LogFeedSource => ({
      id: `${name}/${part}`,
      label: `${name}/${part}`,
      ...(state === undefined ? {} : { state }),
      labels: { instance: name, part },
    });
    const SET = [
      instance('web-7b56c9d8f4-abcde', 'app'),
      instance('web-7b56c9d8f4-abcde', 'sidecar'),
      instance('web-7b56c9d8f4-fghij', 'app'),
      instance('web-7b56c9d8f4-fghij', 'sidecar'),
    ];
    const labels = (sources: LogSources, list: readonly LogFeedSource[]) =>
      list.map((source) => sources.tag(source.id)?.label);

    it('is the words after the start the instances share, and the label stays whole: the rows of one set are told apart by what differs, not by what they have in common', () => {
      const sources = new LogSources();
      sources.learn(SET, [INSTANCE, PART]);
      expect(texts(sources, SET)).toEqual([
        'abcde · app',
        'abcde · sidecar',
        'fghij · app',
        'fghij · sidecar',
      ]);
      expect(labels(sources, SET)).toEqual(SET.map((source) => source.label));
    });

    it.each(['-', '_', '.', '/', ':'])(
      'is cut back to the last separator, so that a word is never split: the separator is %j',
      (separator) => {
        const sources = new LogSources();
        const list = [
          instance(`web${separator}7b56${separator}abcde`, 'app'),
          instance(`web${separator}7b56${separator}abxyz`, 'app'),
        ];
        sources.learn(list, [INSTANCE, PART]);
        expect(texts(sources, list)).toEqual(['abcde', 'abxyz']);
      },
    );

    it('leaves a value alone when the values share no start, and when what they share holds no whole word: the column never says half a word', () => {
      const sources = new LogSources();
      const apart = [instance('alpha', 'app'), instance('beta', 'app')];
      sources.learn(apart, [INSTANCE, PART]);
      expect(texts(sources, apart)).toEqual(['alpha', 'beta']);
      const joined = new LogSources();
      const near = [instance('unit1', 'app'), instance('unit2', 'app')];
      joined.learn(near, [INSTANCE, PART]);
      expect(texts(joined, near)).toEqual(['unit1', 'unit2']);
    });

    it('says the whole name while one value is known, and the words that differ when a second comes: the start of one value is the value', () => {
      const sources = new LogSources();
      const first = instance('web-7b56c9d8f4-abcde', 'sidecar');
      sources.learn([first], [INSTANCE, PART]);
      expect(sources.tag(first.id)?.text).toBe('web-7b56c9d8f4-abcde/sidecar');
      const second = instance('web-7b56c9d8f4-fghij', 'sidecar');
      sources.learn([first, second], [INSTANCE, PART]);
      expect(texts(sources, [first, second])).toEqual(['abcde', 'fghij']);
    });

    it('leaves the start in for every value when one value is that start and no more: the column would say nothing of it, so each value says what it is', () => {
      const sources = new LogSources();
      // `web-` is a value and the start of the others: leaving it out would leave that value empty. (`web` is a value too in the second set: it has no separator after it, so there is nothing to cut back to.)
      const empty = [
        instance('web-', 'app'),
        instance('web-abc', 'app'),
        instance('web-abd', 'app'),
      ];
      sources.learn(empty, [INSTANCE, PART]);
      expect(texts(sources, empty)).toEqual(['web-', 'web-abc', 'web-abd']);
      const bare = new LogSources();
      const bareSet = [instance('web', 'app'), instance('web-abc', 'app')];
      bare.learn(bareSet, [INSTANCE, PART]);
      expect(texts(bare, bareSet)).toEqual(['web', 'web-abc']);
    });

    it('takes a value that is longer than the start it shares with the others, and says what is left of it after the last separator that leaves four characters: `a-bcde` and `a-bcde-fghi` share `a-bcde`, cut back to `a-`', () => {
      const sources = new LogSources();
      const list = [instance('a-bcde', 'app'), instance('a-bcde-fghi', 'app')];
      sources.learn(list, [INSTANCE, PART]);
      expect(texts(sources, list)).toEqual(['bcde', 'bcde-fghi']);
    });

    // The floor of the column (the follow-up to the first real run of LOGS-MS: leaving out `worker-` of `worker-1` and `worker-2` said `1` and `2`, and `db-0`, `db-1` and `db-2` said `0`, `1` and `2`). A start goes only while every value keeps
    // four characters at least; the cut moves back one separator at a time until they do, and when no cut does, the values of the dimension are said whole.
    it.each([
      {
        why: 'says a name whole when what is left of each is a number',
        names: ['db-0', 'db-1', 'db-2'],
        said: ['db-0', 'db-1', 'db-2'],
      },
      {
        why: 'says a name whole when what is left of each is one character',
        names: ['worker-1', 'worker-2'],
        said: ['worker-1', 'worker-2'],
      },
      {
        why: 'leaves out the start when what is left of each is a word',
        names: ['web-7b56c9d8f4-abcde', 'web-7b56c9d8f4-fghij'],
        said: ['abcde', 'fghij'],
      },
      {
        why: 'cuts back one separator when the last leaves too little: `api-server-1` says `server-1`',
        names: ['api-server-1', 'api-server-2'],
        said: ['server-1', 'server-2'],
      },
      {
        why: 'cuts back two separators when one is not enough',
        names: ['abcd-e-f-1', 'abcd-e-f-2'],
        said: ['e-f-1', 'e-f-2'],
      },
      {
        why: 'keeps three characters of each value whole: it is not enough',
        names: ['ab-cde', 'ab-cdf'],
        said: ['ab-cde', 'ab-cdf'],
      },
      {
        why: 'leaves out the start when four characters are left of each value: it is enough',
        names: ['ab-cdef', 'ab-cdeg'],
        said: ['cdef', 'cdeg'],
      },
      {
        why: 'moves the cut back for every value when one value is too short for it',
        names: ['web-7b56c9d8f4-abcde', 'web-7b56c9d8f4-fghij', 'web-7b56c9d8f4-x'],
        said: ['7b56c9d8f4-abcde', '7b56c9d8f4-fghij', '7b56c9d8f4-x'],
      },
    ])('$why', ({ names, said }) => {
      const sources = new LogSources();
      const list = names.map((name) => instance(name, 'app'));
      sources.learn(list, [INSTANCE, PART]);
      expect(texts(sources, list)).toEqual(said);
    });

    it('works the start out for each dimension on its own, and says each value of the dimensions that vary without its own', () => {
      const sources = new LogSources();
      const list = [
        instance('web-7b56-abcde', 'proc-alpha'),
        instance('web-7b56-fghij', 'proc-alpha'),
        instance('web-7b56-abcde', 'proc-bravo'),
      ];
      sources.learn(list, [INSTANCE, PART]);
      expect(texts(sources, list)).toEqual(['abcde · alpha', 'fghij · alpha', 'abcde · bravo']);
    });

    it('counts only the values of the sources it has heard of: a source the feed lists as available is in its catalog and has no say until its state moves on', () => {
      const sources = new LogSources();
      const first = instance('web-7b56c9d8f4-abcde', 'app');
      const other = instance('batch-3a-zzzzz', 'app', 'available');
      sources.learn([first, other], [INSTANCE, PART]);
      // One value is known: the whole name. The catalog's other value is not heard of, so it does not shorten what the first says.
      expect(sources.tag(first.id)?.text).toBe('web-7b56c9d8f4-abcde/app');
      const second = instance('web-7b56c9d8f4-fghij', 'app');
      sources.learn([first, other, second], [INSTANCE, PART]);
      expect(texts(sources, [first, second])).toEqual(['abcde', 'fghij']);
      // Its state moves on and it is heard of: the instances no longer share `web-7b56c9d8f4-`, so each says what it is.
      sources.learn([first, { ...other, state: 'waiting' }, second], [INSTANCE, PART]);
      sources.note(other.id);
      expect(texts(sources, [first, second, other])).toEqual([
        'web-7b56c9d8f4-abcde',
        'web-7b56c9d8f4-fghij',
        'batch-3a-zzzzz',
      ]);
    });

    it('does not count a source that has no value for the dimension, and says its label when it has none of the dimensions that vary', () => {
      const sources = new LogSources();
      const bare: LogFeedSource = { id: 'batch', label: 'the nightly batch' };
      const list = [...SET, bare];
      sources.learn(list, [INSTANCE, PART]);
      expect(texts(sources, list)).toEqual([
        'abcde · app',
        'abcde · sidecar',
        'fghij · app',
        'fghij · sidecar',
        'the nightly batch',
      ]);
    });

    describe('when the set of values changes', () => {
      const joiner = instance('web-6c4d8f9b7-qrstu', 'app');

      it('gives the sources before a new value that shortens the start their new words in the same call, and a new tag to those and to no other source', () => {
        const sources = new LogSources();
        const bare: LogFeedSource = { id: 'batch', label: 'the nightly batch' };
        sources.learn([...SET, bare], [INSTANCE, PART]);
        const before = [...SET, bare].map((source) => sources.tag(source.id));
        expect(sources.learn([...SET, bare, joiner], [INSTANCE, PART])).toBe(true);
        // The two sets share `web-` now, and no more.
        expect(texts(sources, [...SET, joiner])).toEqual([
          '7b56c9d8f4-abcde · app',
          '7b56c9d8f4-abcde · sidecar',
          '7b56c9d8f4-fghij · app',
          '7b56c9d8f4-fghij · sidecar',
          '6c4d8f9b7-qrstu · app',
        ]);
        // The sources whose words changed have a new tag; the one with none to change is the same object, so that its rows are not drawn again.
        [...SET].forEach((source, index) => {
          expect(sources.tag(source.id)).not.toBe(before[index]);
        });
        expect(sources.tag(bare.id)).toBe(before[SET.length]);
      });

      it('keeps every tag that is there while a new value keeps the start: the rows of the sources before it are not drawn again for it', () => {
        const sources = new LogSources();
        sources.learn(SET, [INSTANCE, PART]);
        const before = SET.map((source) => sources.tag(source.id));
        const sibling = instance('web-7b56c9d8f4-klmno', 'app');
        expect(sources.learn([...SET, sibling], [INSTANCE, PART])).toBe(true);
        SET.forEach((source, index) => {
          expect(sources.tag(source.id)).toBe(before[index]);
        });
        expect(sources.tag(sibling.id)?.text).toBe('klmno · app');
      });

      it('keeps every tag and says nothing changed when the values are listed again as other objects: the set of values is what it was', () => {
        const sources = new LogSources();
        sources.learn(SET, [INSTANCE, PART]);
        const before = SET.map((source) => sources.tag(source.id));
        const again = SET.map((source) => ({ ...source, labels: { ...source.labels } }));
        expect(sources.learn(again, [INSTANCE, PART])).toBe(false);
        SET.forEach((source, index) => {
          expect(sources.tag(source.id)).toBe(before[index]);
        });
      });

      // The start is worked out when the set of values changes and for no row and no listing that leaves the set as it was. What is counted is the pass over the distinct values that works it out, which is the only
      // reader of a map's keys in the registry: a listing that leaves the set of values as it was must not make that pass, and one that adds a value must.
      it('works the start out again only when a value comes or goes: the same values listed again as other objects work out nothing', () => {
        const passes = vi.spyOn(Map.prototype, 'keys');
        try {
          const sources = new LogSources();
          // One source for each value, so that listing the same values again takes each value out of the set before it is put back, unless the new values are counted first.
          const list = [
            instance('web-7b56c9d8f4-abcde', 'app'),
            instance('web-7b56c9d8f4-fghij', 'app'),
          ];
          sources.learn(list, [INSTANCE, PART]);
          const first = passes.mock.calls.length;
          expect(first).toBeGreaterThan(0);
          sources.learn(
            list.map((source) => ({ ...source, labels: { ...source.labels } })),
            [INSTANCE, PART],
          );
          expect(passes.mock.calls.length).toBe(first);
          sources.learn([...list, instance('web-6c4d8f9b7-qrstu', 'app')], [INSTANCE, PART]);
          expect(passes.mock.calls.length).toBeGreaterThan(first);
        } finally {
          passes.mockRestore();
        }
      });

      it('keeps the words of a value that stays while another source gives it up: a value that two sources have is in the set until both have given it up', () => {
        const sources = new LogSources();
        const [first, second, third] = [
          instance('web-alpha-1', 'app'),
          instance('web-bravo-2', 'app'),
          instance('web-alpha-1', 'sidecar'),
        ];
        const one = [first, second, third];
        sources.learn(one, [INSTANCE, PART]);
        expect(texts(sources, one)).toEqual([
          'alpha-1 · app',
          'bravo-2 · app',
          'alpha-1 · sidecar',
        ]);
        // The third source gives up `web-alpha-1` for `web-bravo-2`: the first still has the value, so the set of values is what it was, and so are the words of the first two.
        const moved = [
          first,
          second,
          { ...third, labels: { instance: 'web-bravo-2', part: 'sidecar' } },
        ];
        sources.learn(moved, [INSTANCE, PART]);
        expect(texts(sources, moved)).toEqual([
          'alpha-1 · app',
          'bravo-2 · app',
          'bravo-2 · sidecar',
        ]);
      });

      it('says less of the words when the value that shortened the start goes: the start is worked out again from the values that are left', () => {
        const sources = new LogSources();
        const [low, odd, high] = [
          instance('web-alpha-0001', 'app'),
          instance('web-bravo-0002', 'app'),
          instance('web-alpha-0003', 'app'),
        ];
        const list = [low, odd, high];
        sources.learn(list, [INSTANCE, PART]);
        expect(texts(sources, list)).toEqual(['alpha-0001', 'bravo-0002', 'alpha-0003']);
        // The feed gives the odd source another value, which starts as the others do.
        const fixed = [low, { ...odd, labels: { instance: 'web-alpha-0009', part: 'app' } }, high];
        expect(sources.learn(fixed, [INSTANCE, PART])).toBe(true);
        expect(texts(sources, fixed)).toEqual(['0001', '0009', '0003']);
      });

      it('moves the cut back for every value while a value is too short for it, and forward again when the source that has it gives it up', () => {
        const sources = new LogSources();
        const [abcde, fghij, short] = [
          instance('web-7b56c9d8f4-abcde', 'app'),
          instance('web-7b56c9d8f4-fghij', 'app'),
          instance('web-7b56c9d8f4-x', 'app'),
        ];
        sources.learn([abcde, fghij], [INSTANCE, PART]);
        expect(texts(sources, [abcde, fghij])).toEqual(['abcde', 'fghij']);
        // `x` is too short for the cut that leaves `abcde`: the cut moves back for all three.
        const three = [abcde, fghij, short];
        expect(sources.learn(three, [INSTANCE, PART])).toBe(true);
        expect(texts(sources, three)).toEqual([
          '7b56c9d8f4-abcde',
          '7b56c9d8f4-fghij',
          '7b56c9d8f4-x',
        ]);
        // The source gives `x` up for a value that is long enough: the cut is where it was.
        const grown = [
          abcde,
          fghij,
          { ...short, labels: { instance: 'web-7b56c9d8f4-klmno', part: 'app' } },
        ];
        expect(sources.learn(grown, [INSTANCE, PART])).toBe(true);
        expect(texts(sources, grown)).toEqual(['abcde', 'fghij', 'klmno']);
      });
    });

    it('does not change the hue of a value: a hue goes by the whole value, and the start that is left out is only for the words', () => {
      const sources = new LogSources();
      sources.learn(SET, [INSTANCE, PART]);
      expect(hues(sources, SET)).toEqual(['blue', 'blue', 'purple', 'purple']);
      sources.learn([...SET, instance('web-6c4d8f9b7-qrstu', 'app')], [INSTANCE, PART]);
      expect(hues(sources, SET)).toEqual(['blue', 'blue', 'purple', 'purple']);
    });
  });

  describe('when the first dimension that varies changes after hues were given', () => {
    // The rule chosen: the hues are given again by the new dimension, in the order the view heard of the sources. A value takes the hue its first source showed, when no value before it took that hue; a value with no such
    // hue takes the hue least used. So the source that was shown first in each value keeps its hue, and a source whose hue goes is one that shared its value with a source heard of before it.
    it('keeps the hue of the first source of each value: a second group in a log that had one group of two parts', () => {
      const sources = new LogSources();
      const one = [member('g0', 'app'), member('g0', 'sidecar')];
      sources.learn(one, [GROUP, PART]);
      expect(hues(sources, one)).toEqual(['blue', 'purple']);
      const two = [...one, member('g1', 'app'), member('g1', 'sidecar')];
      expect(sources.learn(two, [GROUP, PART])).toBe(true);
      expect(hues(sources, two)).toEqual(['blue', 'blue', 'purple', 'purple']);
      expect(texts(sources, two)).toEqual(['g0 · app', 'g0 · sidecar', 'g1 · app', 'g1 · sidecar']);
    });

    it('gives a value that no source showed a hue for the hue least used, ties in the order of the series, and not the one that follows the last hue given', () => {
      const sources = new LogSources();
      // Three sources that lines named: a hue each (blue, purple, cyan). Then the feed lists them with labels: a and b are of one group, c of another. The hues are given again by group: a's group keeps blue and c's keeps cyan,
      // and purple, which b showed, is free. A new group takes purple, which is the least used and first in the series, and not green, the one after cyan.
      sources.note('a');
      sources.note('b');
      sources.note('c');
      const listed: LogFeedSource[] = [
        { id: 'a', labels: { group: 'x' } },
        { id: 'b', labels: { group: 'x' } },
        { id: 'c', labels: { group: 'y' } },
      ];
      sources.learn(listed, [GROUP]);
      expect(hues(sources, listed)).toEqual(['blue', 'blue', 'cyan']);
      sources.learn([...listed, { id: 'd', labels: { group: 'z' } }], [GROUP]);
      expect(sources.tag('d')?.hue).toBe('purple');
    });
  });

  describe('the tags', () => {
    it('are the same objects for the sources whose label, words and hue did not change: the same content listed again changes nothing', () => {
      const sources = new LogSources();
      const list = [member('g0', 'app'), member('g1', 'app')];
      expect(sources.learn(list, [GROUP, PART])).toBe(true);
      const before = list.map((source) => sources.tag(source.id));
      expect(sources.learn([member('g0', 'app'), member('g1', 'app')], [GROUP, PART])).toBe(false);
      list.forEach((source, index) => {
        expect(sources.tag(source.id)).toBe(before[index]);
      });
    });

    it('stay the same objects for the sources that were there when a source comes with a value of its own: the rows of a log are not drawn again for a new source', () => {
      const sources = new LogSources();
      const list = [member('g0', 'app'), member('g1', 'app')];
      sources.learn(list, [GROUP, PART]);
      const before = list.map((source) => sources.tag(source.id));
      sources.learn([...list, member('g2', 'app')], [GROUP, PART]);
      list.forEach((source, index) => {
        expect(sources.tag(source.id)).toBe(before[index]);
      });
      expect(sources.tag('g2/app')).toMatchObject({ text: 'g2', hue: 'cyan' });
    });
  });
});

describe('labels that are not a record of text (LOGS-MS review notes)', () => {
  // A Go nil map is sent as JSON null: the listing of a source that carries one is the listing of a source with no values, and no frame of the view throws for it.
  const GROUP: LogFeedDimension = { key: 'group', label: 'Group' };

  it.each([null, 'text', 3, true, ['a', 'b']])(
    'are no values at all when they are %j: the listing does not throw, and the source says its name',
    (labels) => {
      const list = [
        { id: 'odd', labels },
        { id: 'a', labels: { group: 'g0' } },
        { id: 'b', labels: { group: 'g1' } },
      ] as unknown as LogFeedSource[];
      for (const declared of [[GROUP], undefined]) {
        const sources = new LogSources();
        expect(() => {
          sources.learn(list, declared);
        }).not.toThrow();
        expect(sources.tag('odd')).toMatchObject({ label: 'odd', text: 'odd' });
        expect(sources.tag('a')?.text).toBe('g0');
      }
    },
  );

  it('are no values for a source that a line named before the listing gave them', () => {
    const sources = new LogSources();
    sources.learn(
      [
        { id: 'a', state: 'available', labels: null } as unknown as LogFeedSource,
        { id: 'b', labels: { group: 'g1' } },
      ],
      [GROUP],
    );
    expect(() => {
      sources.note('a');
    }).not.toThrow();
    expect(sources.tag('a')?.text).toBe('a');
  });
});

describe('the tags of all the sources', () => {
  const listing = (
    ...entries: Array<readonly [string, LogFeedSourceState | undefined, Record<string, string>?]>
  ): LogFeedSource[] =>
    entries.map(([id, state, labels]) => ({
      id,
      label: id,
      state,
      ...(labels === undefined ? {} : { labels }),
    }));

  it('are the tags of the sources that have one, by id: a source that was not heard of has none', () => {
    const sources = new LogSources();
    expect(sources.tags().size).toBe(0);
    sources.note('a');
    sources.learn(listing(['b', 'waiting'], ['c', 'available']));
    // `b` is selected and has said nothing: it takes no hue yet. `c` is only in the catalog.
    expect([...sources.tags().keys()]).toEqual(['a']);
    sources.note('b');
    expect([...sources.tags().keys()]).toEqual(['a', 'b']);
    expect(sources.tags().get('b')).toBe(sources.tag('b'));
  });

  it('are the same map until a tag changes, so that a reader of it is drawn again only for a change', () => {
    const sources = new LogSources();
    sources.note('a');
    const first = sources.tags();
    expect(sources.tags()).toBe(first);
    sources.note('a');
    expect(sources.tags()).toBe(first);
    // The same listing again changes no tag.
    const list = listing(['a', 'streaming']);
    sources.learn(list);
    const second = sources.tags();
    sources.learn(list);
    expect(sources.tags()).toBe(second);
    // A new name is a new tag, and a new map.
    sources.learn([{ id: 'a', label: 'the first', state: 'streaming' }]);
    expect(sources.tags()).not.toBe(second);
    expect(sources.tags().get('a')?.label).toBe('the first');
    // A source that is heard of is a new tag too.
    const third = sources.tags();
    sources.note('b');
    expect(sources.tags()).not.toBe(third);
    expect(sources.tags().size).toBe(2);
  });

  it('say what the Source column says, with the hue of the value of the first dimension that varies', () => {
    const sources = new LogSources();
    sources.learn(
      listing(
        ['x/1', 'streaming', { group: 'x', part: 'app' }],
        ['x/2', 'streaming', { group: 'x', part: 'side' }],
        ['y/1', 'streaming', { group: 'y', part: 'app' }],
      ),
      [
        { key: 'group', label: 'Group' },
        { key: 'part', label: 'Part' },
      ],
    );
    // A source the feed says is streaming takes its hue when its first line comes.
    for (const id of ['x/1', 'x/2', 'y/1']) {
      sources.note(id);
    }

    expect([...sources.tags().values()].map((tag) => [tag.text, tag.hue])).toEqual([
      ['x · app', 'blue'],
      ['x · side', 'blue'],
      ['y · app', 'purple'],
    ]);
  });
});

describe('the sources an earlier view of the same log heard of (LOGS-MS D9)', () => {
  // The view of a feed that replaces another is made from what the view before knew (`memory`, `remember`): a source the reader turned off, which the new feed lists as available, and one the new feed has not listed yet are still
  // known values of the dimensions, so that the sources the view hears of say the words they had. They are not heard of: no place in the series, no hue, no row, no count.
  const MEMBER: LogFeedDimension = { key: 'member', label: 'Member' };
  const OFF = 'levels-58878c5d56-q28cq';
  const ON = 'levels-58878c5d56-t7v6w';
  const member = (name: string, state: LogFeedSourceState): LogFeedSource => ({
    id: `${name}/app`,
    label: `${name}/app`,
    state,
    labels: { member: name },
  });
  const before = (): LogSources => {
    const sources = new LogSources();
    sources.learn([member(OFF, 'streaming'), member(ON, 'streaming')], [MEMBER]);
    sources.note(`${OFF}/app`);
    sources.note(`${ON}/app`);
    return sources;
  };

  it('keep the words of a source whose sibling is available in the listing of the new feed: the sibling is known, and the source is heard of when its line comes', () => {
    const next = new LogSources();
    next.remember(before().memory());
    next.learn([member(OFF, 'available'), member(ON, 'streaming')], [MEMBER]);
    next.note(`${ON}/app`);
    expect(next.count).toBe(1);
    expect(next.tag(`${ON}/app`)?.text).toBe('t7v6w');
    expect(next.tag(`${OFF}/app`)).toBeUndefined();
    expect(next.words().get(`${OFF}/app`)).toBe('q28cq');
    expect(next.words().get(`${ON}/app`)).toBe('t7v6w');
  });

  it('say their words before the new feed has listed anything, and before a line of theirs: the source said them in the view before', () => {
    const next = new LogSources();
    next.remember(before().memory());
    expect(next.count).toBe(0);
    expect([...next.words()]).toEqual([
      [`${OFF}/app`, 'q28cq'],
      [`${ON}/app`, 't7v6w'],
    ]);
  });

  it('are the same words whether the sibling is on or off: the source says what it said when both were on', () => {
    const both = before();
    const alone = new LogSources();
    alone.remember(both.memory());
    alone.learn([member(ON, 'streaming')], [MEMBER]);
    alone.note(`${ON}/app`);
    expect(alone.tag(`${ON}/app`)?.text).toBe(both.tag(`${ON}/app`)?.text);
  });

  it('are taken over by the listing: a known source that is listed with other values has them, and one that is heard of is no longer only known', () => {
    const next = new LogSources();
    next.remember(before().memory());
    next.learn(
      [
        { ...member(OFF, 'available'), labels: { member: 'levels-58878c5d56-zzzzz' } },
        member(ON, 'streaming'),
      ],
      [MEMBER],
    );
    expect(next.words().get(`${OFF}/app`)).toBe('zzzzz');
    next.learn([member(OFF, 'waiting'), member(ON, 'streaming')], [MEMBER]);
    expect(next.count).toBe(2);
    expect(next.words().get(`${OFF}/app`)).toBe('q28cq');
    expect([...next.memory().keys()].sort()).toEqual([`${OFF}/app`, `${ON}/app`]);
  });

  it('do not make a hue, a place or a tag: a source that was only known takes the next place when a line names it, and says the label the earlier view knew when the new feed does not list it', () => {
    const next = new LogSources();
    next.remember(before().memory());
    next.note(`${ON}/app`);
    expect(next.slotIfKnown(`${OFF}/app`)).toBeUndefined();
    expect(next.slotOf(`${OFF}/app`)).toBe(2);
    expect(next.tag(`${OFF}/app`)).toEqual({
      id: `${OFF}/app`,
      label: `${OFF}/app`,
      text: 'q28cq',
      hue: expect.any(String),
    });
  });

  it('are handed on: a log that is read twice knows the source that was off in the first reading in the third view', () => {
    const second = new LogSources();
    second.remember(before().memory());
    second.learn([member(OFF, 'available'), member(ON, 'streaming')], [MEMBER]);
    second.note(`${ON}/app`);
    const third = new LogSources();
    third.remember(second.memory());
    third.learn([member(OFF, 'available'), member(ON, 'streaming')], [MEMBER]);
    third.note(`${ON}/app`);
    expect(third.tag(`${ON}/app`)?.text).toBe('t7v6w');
  });

  it('do not give words to a source that was listed and had not spoken: its chip says its name in the next view as it did in the one before', () => {
    const early = new LogSources();
    early.learn([member(OFF, 'streaming'), member(ON, 'waiting')], [MEMBER]);
    early.note(`${OFF}/app`);
    expect(early.words().has(`${ON}/app`)).toBe(false);
    const next = new LogSources();
    next.remember(early.memory());
    expect(next.words().has(`${ON}/app`)).toBe(false);
    expect(next.words().has(`${OFF}/app`)).toBe(true);
    // Its value is known all the same: the one that spoke does not say the name of the set.
    expect(next.words().get(`${OFF}/app`)).toBe('q28cq');
  });

  it('give no say to a source no view of the log heard of: a catalog member that was only listed as available changes no words, as in a log that is not read again', () => {
    const next = new LogSources();
    next.remember(before().memory());
    next.learn([member(ON, 'streaming'), member('batch-3a-zzzzz', 'available')], [MEMBER]);
    expect(next.words().has('batch-3a-zzzzz/app')).toBe(false);
    expect(next.words().get(`${ON}/app`)).toBe('t7v6w');
  });

  it('leave the words the same map until a text changes: a reader of it is drawn again for a change and not for a listing', () => {
    const next = new LogSources();
    next.remember(before().memory());
    const words = next.words();
    next.learn([member(OFF, 'available'), member(ON, 'streaming')], [MEMBER]);
    expect(next.words()).toBe(words);
  });
});
