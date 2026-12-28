// The source filter of the log view (LOGS-MS 4.3): the reader hides some sources, and the model draws the rest. A change is one pass over the buffer in the frame after it, however many changes came before the
// frame; the reader keeps the first line they see; the search starts over the shown lines; what the strip, Copy and the selection read is the rows that are shown. The counters of each source (lines held, lines
// evicted, lines dropped) are arrays the model keeps for whoever shows them. The feed and the clock are the test's, as in the ordering tests.
import { describe, expect, it } from 'vitest';
import { SyntheticFeed } from '../components/LogView/syntheticFeed';
import { LEVEL_RANK } from './level';
import { LogViewModel, STATS_INTERVAL_MS, type ViewModelOptions } from './logViewModel';
import type { LogFeedLevel, LogFeedLine, LogFeedSource } from './types';

const FRAME_MS = 16;
const BASE = Date.UTC(2024, 0, 15, 10, 30, 0);
let serial = 0;

/** A line of `source`, written `ms` after the base instant. */
function line(source: string, ms: number, text: string, level?: LogFeedLevel): LogFeedLine {
  serial += 1;
  return { seq: serial, source, timestamp: new Date(BASE + ms).toISOString(), text, level };
}

/** The clock of a test: frames run when it passes a multiple of 16 ms, timers when it passes their time. */
class Clock {
  now = 0;
  private serial = 0;
  private readonly frames = new Map<number, () => void>();
  private readonly timers = new Map<number, { readonly at: number; readonly run: () => void }>();

  readonly schedule = (callback: () => void): (() => void) => {
    const id = (this.serial += 1);
    this.frames.set(id, callback);
    return () => {
      this.frames.delete(id);
    };
  };

  readonly timer = (callback: () => void, ms: number): (() => void) => {
    const id = (this.serial += 1);
    this.timers.set(id, { at: this.now + ms, run: callback });
    return () => {
      this.timers.delete(id);
    };
  };

  advance(ms: number): void {
    const end = this.now + ms;
    while (this.now < end) {
      this.now = Math.min(end, this.now + FRAME_MS);
      for (const [id, timer] of [...this.timers]) {
        if (timer.at <= this.now) {
          this.timers.delete(id);
          timer.run();
        }
      }

      const asked = [...this.frames.values()];
      this.frames.clear();
      asked.forEach((run) => {
        run();
      });
    }
  }
}

const TWO: readonly LogFeedSource[] = [{ id: 'a' }, { id: 'b' }];

function setup(over: Partial<ViewModelOptions> = {}, sources: readonly LogFeedSource[] = TWO) {
  const clock = new Clock();
  const feed = new SyntheticFeed({ rate: 0, sources });
  const model = new LogViewModel(feed, {
    maxLines: 100_000,
    now: () => clock.now,
    schedule: clock.schedule,
    timer: clock.timer,
    ...over,
  });
  model.setRowHeight(24);
  model.setViewport(600);
  const published: unknown[] = [];
  model.subscribe(() => {
    published.push(model.getSnapshot());
  });
  model.attach();
  return { clock, feed, model, published };
}

/** Sources `a` and `b` write in turn, a line every millisecond: line `i` is `a${i}` for an even `i` and `b${i}` for an odd one. */
function alternating(count: number, level?: LogFeedLevel): LogFeedLine[] {
  return Array.from({ length: count }, (_, index) =>
    line(
      index % 2 === 0 ? 'a' : 'b',
      index,
      `${index % 2 === 0 ? 'a' : 'b'}${String(index)}`,
      level,
    ),
  );
}

/** What the list draws: a line's text, a marker's sentence in brackets, a gap as its count. */
function shown(model: LogViewModel): string[] {
  return model
    .getSnapshot()
    .rows.map(({ entry }) =>
      entry.kind === 'line'
        ? entry.text
        : entry.kind === 'gap'
          ? `[gap ${String(entry.dropped)}]`
          : `[${entry.text}]`,
    );
}

/** The log has these lines on screen: read, held for the stage's 150 ms, and shown. */
function shownLog(count = 10, over: Partial<ViewModelOptions> = {}) {
  const world = setup(over);
  world.feed.push(alternating(count));
  world.clock.advance(300);
  return world;
}

describe('hiding a source', () => {
  it('takes its lines out of the list in the frame after the change, and keeps them in the buffer: the list counts the rows it draws, and the strip the lines it shows', () => {
    const { clock, model } = shownLog();
    expect(model.getSnapshot().count).toBe(10);
    model.setHiddenSources(new Set(['b']));
    // The change is made in a frame, once, and not in the call.
    expect(model.getSnapshot().count).toBe(10);
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a0', 'a2', 'a4', 'a6', 'a8']);
    expect(model.getSnapshot().count).toBe(5);
    expect(model.getSnapshot().buffered).toBe(10);
    expect(model.getStats()).toMatchObject({ shown: 5, total: 10 });
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().count).toBe(10);
    expect(model.getStats()).toMatchObject({ shown: 10, total: 10 });
  });

  it('is one pass and one snapshot for any number of changes before the frame, and no work for the same sources again', () => {
    const { clock, model, published } = shownLog();
    const before = published.length;
    model.setHiddenSources(new Set(['b']));
    model.setHiddenSources(new Set(['a']));
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(published.length).toBe(before + 1);
    expect(shown(model)).toEqual(['a0', 'a2', 'a4', 'a6', 'a8']);
    model.setHiddenSources(new Set(['b']));
    clock.advance(10 * FRAME_MS);
    expect(published.length).toBe(before + 1);
  });

  it('hides the lines of a source that was hidden before it spoke, and the lines that come after the change', () => {
    const { clock, feed, model } = setup();
    model.setHiddenSources(new Set(['z', 'b']));
    feed.push([line('a', 0, 'a0'), line('z', 1, 'z1'), line('b', 2, 'b2'), line('a', 3, 'a3')]);
    clock.advance(300);
    expect(shown(model)).toEqual(['a0', 'a3']);
    expect(model.getSnapshot().buffered).toBe(4);
    feed.push([line('z', 4, 'z4'), line('b', 5, 'b5'), line('a', 6, 'a6')]);
    clock.advance(300);
    expect(shown(model)).toEqual(['a0', 'a3', 'a6']);
  });

  it('shows the lines that name no source whatever is hidden', () => {
    const { clock, feed, model } = setup();
    model.setHiddenSources(new Set(['a', 'b']));
    feed.push([line('a', 0, 'a0'), line('', 1, 'nobody'), line('b', 2, 'b2')]);
    clock.advance(300);
    expect(shown(model)).toEqual(['nobody']);
  });

  it('keeps the line the reader sees first: scrolled back, the list goes to that line in the new rows, or to the next that shows when it is hidden, and again when the source is shown', () => {
    const { clock, model } = shownLog(200);
    model.followOff();
    // The first row in view is the 101st line (ordinal 101, `a100`).
    model.onScroll(24 * 100);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    // The lines of `a` are every other ordinal: ordinal 101 is the 51st of them, row 50.
    expect(model.getSnapshot().scroll).toMatchObject({ top: 24 * 50 });
    expect(model.getSnapshot().following).toBe(false);
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().scroll).toMatchObject({ top: 24 * 100 });

    // The line the reader sees first is hidden: the next line that shows is the place.
    model.setHiddenSources(new Set(['a']));
    clock.advance(FRAME_MS);
    // `b` wrote ordinals 2, 4, ...: the first at or after 101 is 102, the 51st, row 50.
    expect(model.getSnapshot().scroll).toMatchObject({ top: 24 * 50 });
  });

  it('goes on following the end when it followed, and asks the list to be there', () => {
    const { clock, model } = shownLog(200);
    expect(model.getSnapshot().following).toBe(true);
    const was = model.getSnapshot().scroll?.id ?? 0;
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().following).toBe(true);
    expect(model.getSnapshot().scroll).toMatchObject({ top: 'end' });
    expect(model.getSnapshot().scroll?.id).toBeGreaterThan(was);
  });

  it('starts the search over the lines that show: a match in a hidden source is not found', () => {
    const { clock, model } = shownLog(12);
    model.setSearch({ query: '1', regex: false, caseSensitive: false });
    clock.advance(FRAME_MS);
    // b1, a10 and b11.
    expect(model.getSnapshot().search.count).toBe(3);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().search.count).toBe(1);
    expect(
      model
        .getSnapshot()
        .rows.filter((row) => row.hit)
        .map((row) => (row.entry.kind === 'line' ? row.entry.text : '')),
    ).toEqual(['a10']);
  });

  it('counts the lines that came while the reader was scrolled back that the list shows, and not the lines of a hidden source', () => {
    const { clock, feed, model } = shownLog(100);
    model.followOff();
    model.onScroll(0);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    feed.push(
      Array.from({ length: 10 }, (_, index) =>
        line(index % 2 === 0 ? 'a' : 'b', 1000 + index, `more ${String(index)}`),
      ),
    );
    clock.advance(600);
    expect(model.getStats().unseen).toBe(5);
  });

  it('counts the lines that came while the reader was scrolled back again when the sources change: hiding the source they came from leaves none new, and showing it brings them back', () => {
    const { clock, feed, model } = shownLog(100);
    model.followOff();
    model.onScroll(0);
    feed.push(
      Array.from({ length: 20 }, (_, index) => line('b', 1000 + index, `more ${String(index)}`)),
    );
    clock.advance(600);
    expect(model.getStats().unseen).toBe(20);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    // The rows that show are the 50 lines of `a`, and none of them came since the reader left the end.
    expect(model.getStats().unseen).toBe(0);
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    // The first 100 lines were there when the reader left the end, and are not new.
    expect(model.getStats().unseen).toBe(20);
  });

  it('counts again from where the reader left the end the last time: back at the end and away again, the lines before that are not new', () => {
    const { clock, feed, model } = shownLog(100);
    model.followOff();
    feed.push(
      Array.from({ length: 20 }, (_, index) => line('b', 1000 + index, `first ${String(index)}`)),
    );
    clock.advance(600);
    model.jumpToLatest();
    clock.advance(FRAME_MS);
    expect(model.getStats().unseen).toBe(0);
    model.followOff();
    feed.push(
      Array.from({ length: 5 }, (_, index) => line('b', 2000 + index, `second ${String(index)}`)),
    );
    clock.advance(600);
    expect(model.getStats().unseen).toBe(5);
    model.setHiddenSources(new Set(['a']));
    clock.advance(FRAME_MS);
    expect(model.getStats().unseen).toBe(5);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(model.getStats().unseen).toBe(0);
  });

  it('counts again when the minimum level changes: the lines that came while the reader was scrolled back and that the level hides are not new', () => {
    const { clock, feed, model } = shownLog(100);
    model.followOff();
    model.onScroll(0);
    feed.push([
      line('a', 2000, 'quiet one', 'debug'),
      line('b', 2001, 'loud', 'error'),
      line('a', 2002, 'quiet two', 'debug'),
    ]);
    clock.advance(600);
    expect(model.getStats().unseen).toBe(3);
    model.setMinRank(LEVEL_RANK.error);
    clock.advance(FRAME_MS);
    expect(model.getStats().unseen).toBe(1);
    model.setMinRank(0);
    clock.advance(FRAME_MS);
    expect(model.getStats().unseen).toBe(3);
  });

  it('says no line is new to a reader who follows the end, whatever the sources', () => {
    const { clock, model } = shownLog(100);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(model.getStats().unseen).toBe(0);
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    expect(model.getStats().unseen).toBe(0);
  });

  it('copies and selects the lines that show: Copy writes the rows of the list, and the selection of everything is the same rows', () => {
    const { clock, model } = shownLog(6);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    const copied = model.copyLines();
    expect(copied?.lines).toBe(3);
    expect(
      copied?.text
        .split('\n')
        .map((text) => text.replace(/^\d\d:\d\d:\d\d\.\d{3} {2}/, '').replace(/^\S*\s+/, '')),
    ).toEqual(['a  a0', 'a  a2', 'a  a4']);
    model.selectAll();
    expect(model.copyText()?.split('\n')).toHaveLength(3);
  });

  it('composes with the level filter: a line shows when it passes both', () => {
    const { clock, feed, model } = setup();
    feed.push([
      line('a', 0, 'a0', 'error'),
      line('b', 1, 'b1', 'error'),
      line('a', 2, 'a2', 'debug'),
    ]);
    clock.advance(300);
    model.setMinRank(LEVEL_RANK.error);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a0']);
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    expect(shown(model)).toEqual(['a0', 'b1']);
  });

  it('says the sources hide every line when they do, and not when a shown source has lines, when nothing is hidden, or when the log holds nothing', () => {
    const { clock, feed, model } = setup();
    expect(model.getSnapshot().sourcesHidden).toBe(false);
    model.setHiddenSources(new Set(['a', 'b']));
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().sourcesHidden).toBe(false);
    feed.push(alternating(6));
    clock.advance(300);
    expect(model.getSnapshot().count).toBe(0);
    expect(model.getSnapshot().buffered).toBe(6);
    expect(model.getSnapshot().sourcesHidden).toBe(true);
    model.setHiddenSources(new Set(['a']));
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().count).toBe(3);
    expect(model.getSnapshot().sourcesHidden).toBe(false);
    model.setHiddenSources(new Set());
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().sourcesHidden).toBe(false);
  });

  it('keeps the index in step as the buffer evicts: the rows are those of the lines that are held and shown', () => {
    const { clock, feed, model } = setup({ maxLines: 6 });
    model.setHiddenSources(new Set(['b']));
    feed.push(alternating(20));
    clock.advance(300);
    // The buffer holds lines 14 to 19: a14, b15, a16, b17, a18, b19.
    expect(shown(model)).toEqual(['a14', 'a16', 'a18']);
    expect(model.getSnapshot().buffered).toBe(6);
    expect(model.getSnapshot().count).toBe(3);
  });
});

describe('what an entry says of its source', () => {
  it('is the interned index of the source, the order the view heard of them in, and nothing for a line that names none', () => {
    const { clock, feed, model } = setup();
    feed.push([line('b', 0, 'first'), line('a', 1, 'second'), line('', 2, 'nobody')]);
    clock.advance(300);
    // `a` and `b` were listed in that order, so they were heard of in it.
    const indexes = [0, 1, 2].map((row) => {
      const entry = model.entryAt(row);
      return entry.kind === 'line' ? entry.sourceIndex : -1;
    });
    expect(indexes).toEqual([1, 0, undefined]);
  });
});

describe('the counters of each source', () => {
  // What a picker and the strip read: held, evicted and dropped before they were read, as of the strip's last tell (at most every STATS_INTERVAL_MS), and whether the dropped count is the feed's word or an estimate.
  it('count the lines held for each source, and none evicted or dropped', () => {
    const { model } = shownLog(10);
    expect(model.sourceCounts('a')).toEqual({ retained: 5, evicted: 0, dropped: 0, exact: true });
    expect(model.sourceCounts('b')).toEqual({ retained: 5, evicted: 0, dropped: 0, exact: true });
    expect(model.sourceCounts('nobody')).toBeUndefined();
  });

  it('count the lines the buffer evicts, by source: what is held and what went', () => {
    const { model } = shownLog(10, { maxLines: 4 });
    // The buffer holds a6, b7, a8, b9.
    expect(model.sourceCounts('a')).toEqual({ retained: 2, evicted: 3, dropped: 0, exact: true });
    expect(model.sourceCounts('b')).toEqual({ retained: 2, evicted: 3, dropped: 0, exact: true });
  });

  it('count the lines a smaller cap gives up, and go back to nothing when the view is cleared', () => {
    const { clock, model } = shownLog(10);
    model.setMaxLines(4);
    clock.advance(FRAME_MS);
    expect(model.sourceCounts('a')).toEqual({ retained: 2, evicted: 3, dropped: 0, exact: true });
    model.clear();
    clock.advance(FRAME_MS);
    expect(model.sourceCounts('a')).toEqual({ retained: 0, evicted: 0, dropped: 0, exact: true });
    expect(model.sourceCounts('b')).toEqual({ retained: 0, evicted: 0, dropped: 0, exact: true });
  });

  it('keep the lines of a hidden source: hiding is a view of the lines, and nothing is lost', () => {
    const { clock, model } = shownLog(10);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(model.sourceCounts('b')).toEqual({ retained: 5, evicted: 0, dropped: 0, exact: true });
  });

  it('move at the pace of the strip: told at most every 250 ms while lines come every frame, and what a reader reads changes only when it is told', () => {
    const { clock, feed, model } = shownLog(10);
    const told: number[] = [];
    model.subscribeCounts(() => {
      told.push(clock.now);
    });
    let read = model.sourceCounts('a');
    let moves = 0;
    for (let step = 0; step < 100; step += 1) {
      feed.push([line('a', 5000 + step, `more ${String(step)}`)]);
      clock.advance(FRAME_MS);
      const next = model.sourceCounts('a');
      if (next !== read) {
        moves += 1;
        // It moved in the frame that told it, and in no other.
        expect(told.at(-1)).toBe(clock.now);
        read = next;
      }
    }

    expect(moves).toBe(told.length);
    expect(told.length).toBeGreaterThan(3);
    told.slice(1).forEach((at, index) => {
      expect(at - (told[index] ?? 0)).toBeGreaterThanOrEqual(STATS_INTERVAL_MS);
    });
  });

  it('give the same object for a source until one of its counts moves: a store can read it', () => {
    const { clock, feed, model } = shownLog(10);
    const first = model.sourceCounts('b');
    feed.push([line('a', 5000, 'only a')]);
    clock.advance(600);
    expect(model.sourceCounts('b')).toBe(first);
    expect(model.sourceCounts('a')?.retained).toBe(6);
  });

  it("tell the lines the feed dropped before the first line of the batch that follows to that line's source: an estimate, because the feed does not say whose lines it dropped", () => {
    const { clock, feed, model } = shownLog(4);
    feed.drop(3);
    feed.push([line('b', 100, 'after the drop')]);
    clock.advance(600);
    expect(model.sourceCounts('b')).toMatchObject({ dropped: 3, exact: false });
    expect(model.sourceCounts('a')).toMatchObject({ dropped: 0, exact: false });
  });

  it('tell the lines the feed dropped to the sources it names when it says whose they were: the count is exact, and is what the strip counts as unread', () => {
    const { clock, feed, model } = shownLog(4);
    feed.drop(5, { a: 3, b: 2 });
    feed.push([line('a', 100, 'after the drop')]);
    clock.advance(600);
    expect(model.sourceCounts('a')).toMatchObject({ dropped: 3, exact: true });
    expect(model.sourceCounts('b')).toMatchObject({ dropped: 2, exact: true });
    expect(model.getStats().unread).toBe(5);
  });

  it('tell what a feed that names some of the lines it dropped did not account for to the source of the line that follows, and say the count is an estimate', () => {
    const { clock, feed, model } = shownLog(4);
    feed.drop(7, { a: 3, b: 2 });
    feed.push([line('b', 100, 'after the drop')]);
    clock.advance(600);
    expect(model.sourceCounts('a')).toMatchObject({ dropped: 3, exact: false });
    expect(model.sourceCounts('b')).toMatchObject({ dropped: 4, exact: false });
  });

  it('are exact again when the view is cleared: what was estimated is forgotten with the counts', () => {
    const { clock, feed, model } = shownLog(4);
    feed.drop(3);
    feed.push([line('b', 100, 'after the drop')]);
    clock.advance(600);
    expect(model.sourceCounts('b')?.exact).toBe(false);
    model.clear();
    clock.advance(FRAME_MS);
    expect(model.sourceCounts('b')).toEqual({ retained: 0, evicted: 0, dropped: 0, exact: true });
  });
});

describe('what the model keeps to its own rules (LOGS-MS review finding 7)', () => {
  it("says the sources hide every line only when the sources that show hold none: a level that hides the lines of a source that shows is the level's doing", () => {
    const { clock, feed, model } = setup();
    feed.push([line('a', 0, 'a0', 'debug'), line('b', 1, 'b1', 'debug')]);
    clock.advance(300);
    model.setMinRank(LEVEL_RANK.error);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    expect(model.getSnapshot().count).toBe(0);
    expect(model.getSnapshot().sourcesHidden).toBe(false);
  });

  it('keeps the line the reader sees first when the scroll stops inside a row: the row they are in, and not the one after it', () => {
    const { clock, model } = shownLog(200);
    model.followOff();
    model.onScroll(24 * 100 + 10);
    model.setHiddenSources(new Set(['b']));
    clock.advance(FRAME_MS);
    // The row they are in is the 101st line, `a100`: the 51st line of `a`, row 50. The row after it is `b101`, which is hidden, and the next that shows is row 51.
    expect(model.getSnapshot().scroll).toMatchObject({ top: 24 * 50 });
  });
});
