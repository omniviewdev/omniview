// The layout of a wrapped log list (LOGS-MS D11, MNR-L1): one height for each row the buffer holds, from the arithmetic of `wrapRows` and from what the DOM said of the lines that
// arithmetic cannot size, kept in a prefix-sum index (`heightIndex`) that mirrors the buffer: a row added at the tail, the oldest taken from the head, a whole build again when the
// columns or the filter change. The model asks it how far down a row is and which row is at an offset; a row asks it how tall it is and whether it is cut. The buffer here is the real
// one, and the sum of the heights the slow way is the test's.
import { describe, expect, it } from 'vitest';
import { LineBuffer } from './lineBuffer';
import type { GapEntry, LineEntry, LogEntry } from './types';
import { WrapLayout } from './wrapLayout';

const line = (n: number, text: string): LineEntry => ({
  kind: 'line',
  n,
  seq: n,
  source: '',
  timestamp: '',
  text,
  level: undefined,
  runs: undefined,
});
const gap = (n: number): GapEntry => ({ kind: 'gap', n, dropped: 5 });

/** 80 columns of 8 px, a 24 px row and an 18 px line: the numbers the tests of a row are written in. */
const GEOMETRY = { lineHeight: 18, cellWidth: 8, width: 640 };

/** A layout and the buffer it mirrors, fed the way the model feeds them: an entry is pushed into the buffer, and the layout takes it and gives up the one the buffer pushed out. */
function world(capacity: number, options: { readonly maxHeight?: number } = {}) {
  const buffer = new LineBuffer(capacity);
  const layout = new WrapLayout(capacity, options);
  layout.setMetrics(GEOMETRY);
  const everyRow = () => true;
  const push = (entry: LogEntry, shows = true): number => {
    const evicted = buffer.push(entry);
    return layout.append(entry, shows, evicted);
  };

  /** The heights of the rows the layout holds, one by one, as the layout says them. */
  const heights = () => Array.from({ length: buffer.length }, (_, index) => layout.heightAt(index));
  return { buffer, layout, push, heights, everyRow };
}

const lineOf = (characters: number, n: number) => line(n, 'x'.repeat(characters));

describe('a row that is a marker, or one line', () => {
  it("is the height of the density's row while no width has been measured: a line is not made taller by a width nobody knows", () => {
    const { layout, push } = world(10);
    const unmeasured = new WrapLayout(10);
    expect(unmeasured.columns).toBe(0);
    unmeasured.append(lineOf(500, 1), true, undefined);
    expect(unmeasured.heightAt(0)).toBe(24);
    // The same line where the columns are known: 500 characters are 7 rows.
    push(lineOf(500, 1));
    expect(layout.columns).toBe(80);
    expect(layout.heightAt(0)).toBe(24 + 18 * 6);
  });

  it('takes the rows its characters make at the columns of the cell: 80 characters are one row of 24 px and 81 are two, of 42 px', () => {
    const { layout, push, heights } = world(10);
    push(lineOf(80, 1));
    push(lineOf(81, 2));
    push(lineOf(160, 3));
    push(lineOf(161, 4));
    push(line(5, ''));
    expect(heights()).toEqual([24, 42, 42, 60, 24]);
    expect(layout.total).toBe(24 + 42 + 42 + 60 + 24);
  });

  it('gives a marker one row, whatever the columns: a gap, and the marker of a source that joined', () => {
    const { layout, push, heights } = world(10);
    push(gap(1));
    push({
      kind: 'marker',
      n: 2,
      text: `${'a very long sentence '.repeat(40)}joined`,
      sourceIndex: 0,
    });
    expect(heights()).toEqual([24, 24]);
    expect(layout.total).toBe(48);
  });

  it('takes no room for a row the filter hides, and the rows after it are as near as if it were not there', () => {
    const { layout, push, heights } = world(10);
    push(lineOf(100, 1));
    push(lineOf(100, 2), false);
    push(lineOf(10, 3));
    expect(heights()).toEqual([42, 0, 24]);
    expect(layout.offsetOf(2)).toBe(42);
    expect(layout.rowAt(42)).toBe(2);
  });
});

describe('the columns', () => {
  it('are told with a width and a cell, and the rows are built again for them when the count of columns moves, not for a width that moves by less than a cell', () => {
    const { layout, push, buffer, everyRow } = world(10);
    push(lineOf(100, 1));
    expect(layout.heightAt(0)).toBe(42);
    const before = layout.rebuilds;
    // The same cell and a width 3 px more: still 80 columns.
    expect(layout.setMetrics({ ...GEOMETRY, width: 643 })).toBe(false);
    // A width of 100 columns.
    expect(layout.setMetrics({ ...GEOMETRY, width: 800 })).toBe(true);
    expect(layout.columns).toBe(100);
    expect(layout.rebuilds).toBe(before);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.rebuilds).toBe(before + 1);
    expect(layout.heightAt(0)).toBe(24);
  });

  it('are kept as they were when the list measures no width or no cell, as a list that is hidden does: nothing is to be built again, and what the DOM said of the lines is still true', () => {
    const { layout, push } = world(10);
    const tabbed = line(1, `a\t${'x'.repeat(200)}`);
    push(tabbed);
    expect(layout.measure(0, tabbed, 18 * 5)).toBe(true);
    expect(layout.heightAt(0)).toBe(24 + 4 * 18);
    const epoch = layout.epoch;
    for (const hidden of [
      { lineHeight: 0, cellWidth: 0, width: 0 },
      { ...GEOMETRY, width: 0 },
      { ...GEOMETRY, cellWidth: 0 },
    ]) {
      expect(layout.setMetrics(hidden)).toBe(false);
    }

    expect(layout.columns).toBe(80);
    expect(layout.epoch).toBe(epoch);
    expect(layout.heightAt(0)).toBe(24 + 4 * 18);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 5, measure: false });
    // Shown again at the width it had: nothing moved, so nothing is to be built.
    expect(layout.setMetrics(GEOMETRY)).toBe(false);
    expect(layout.epoch).toBe(epoch);
  });

  it('are told again when the line height or the cell changes, because every row is another height', () => {
    const { layout } = world(10);
    expect(layout.setMetrics({ ...GEOMETRY, lineHeight: 20 })).toBe(true);
    expect(layout.setMetrics({ ...GEOMETRY, lineHeight: 20, cellWidth: 8.5, width: 680 })).toBe(
      true,
    );
    expect(layout.columns).toBe(80);
    expect(layout.setMetrics({ ...GEOMETRY, lineHeight: 20, cellWidth: 8.5, width: 680 })).toBe(
      false,
    );
  });

  it('are built in one pass: each row of the buffer is asked once, the rows the filter hides take no room, and nothing of what the layout held before is left', () => {
    const { layout, push, buffer } = world(10);
    for (let n = 1; n <= 6; n += 1) {
      push(lineOf(100 * n, n));
    }

    const asked: number[] = [];
    layout.rebuild(
      buffer,
      (entry) => {
        asked.push(entry.n);
        return entry.n % 2 === 1;
      },
      false,
    );
    expect(asked).toEqual([1, 2, 3, 4, 5, 6]);
    expect([0, 1, 2, 3, 4, 5].map((index) => layout.heightAt(index))).toEqual([
      42,
      0,
      24 + 18 * 3,
      0,
      24 + 18 * 6,
      0,
    ]);
    expect(layout.total).toBe(42 + 78 + 132);
  });

  it('count a row height the density changes: another row is another height for every row', () => {
    const { layout, push } = world(10);
    push(lineOf(100, 1));
    expect(layout.setRowHeight(32)).toBe(true);
    expect(layout.setRowHeight(32)).toBe(false);
    layout.rebuild({ length: 1, at: () => lineOf(100, 1) }, () => true, false);
    expect(layout.heightAt(0)).toBe(50);
    expect(layout.markerHeight).toBe(32);
  });
});

describe('the index of a buffer that is full', () => {
  it('keeps the sum right as rows are added at the tail and taken from the head, over many times round the ring, and says the px each row took away', () => {
    const capacity = 7;
    const { layout, push, buffer } = world(capacity);
    const held: number[] = [];
    for (let n = 1; n <= 61; n += 1) {
      const characters = 1 + ((n * 37) % 700);
      const rows = Math.ceil(characters / 80);
      const removed = push(lineOf(characters, n));
      if (held.length === capacity) {
        expect(removed).toBe(held.shift());
      } else {
        expect(removed).toBe(0);
      }

      held.push(24 + 18 * (rows - 1));
      expect(layout.total).toBe(held.reduce((total, height) => total + height, 0));
      let before = 0;
      for (const [index, height] of held.entries()) {
        expect(layout.offsetOf(index)).toBe(before);
        expect(layout.rowAt(before + height - 1)).toBe(index);
        before += height;
      }
    }

    expect(buffer.length).toBe(capacity);
  });

  it('gives up the oldest rows when the buffer gives up its oldest (a smaller capacity), and says how high they were', () => {
    const { layout, push, buffer } = world(6);
    for (let n = 1; n <= 6; n += 1) {
      push(lineOf(80 * n, n));
    }

    const lost = buffer.resize(4);
    expect(lost.map((entry) => entry.n)).toEqual([1, 2]);
    expect(layout.evict(lost)).toBe(24 + 42);
    expect(layout.total).toBe(60 + 78 + 96 + 114);
  });

  it('grows with the buffer, and the rows are laid out again from the buffer', () => {
    const { layout, push, buffer, everyRow } = world(3);
    for (let n = 1; n <= 3; n += 1) {
      push(lineOf(100, n));
    }

    buffer.resize(6);
    layout.grow(6);
    layout.rebuild(buffer, everyRow, true);
    push(lineOf(100, 4));
    push(lineOf(100, 5));
    expect(layout.total).toBe(5 * 42);
  });

  it('says whether the slots of its ring are another set when the capacity goes up: not while it stays within a power of two, and the lines are scanned again when it does not', () => {
    // 5 rows are 8 slots, as 6, 7 and 8 are; 9 are 16.
    const { layout, push, buffer, everyRow } = world(5);
    const tabbed = line(1, `a\tb ${'x'.repeat(100)}`);
    push(tabbed);
    expect(layout.shape(tabbed).measure).toBe(true);
    expect(layout.grow(7)).toBe(false);
    // What it kept of the lines is still true: the line is still one that the DOM is asked for, and what the DOM said of it is its rows.
    expect(layout.shape(tabbed).measure).toBe(true);
    layout.measure(0, tabbed, 72);
    expect(layout.grow(8)).toBe(false);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 4, measure: false });
    // The slots are other: the buffer is scanned again, and what the DOM said was for the slots that are gone, so the line is asked again.
    expect(layout.grow(9)).toBe(true);
    layout.rebuild(buffer, everyRow, true);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 2, measure: true });
  });

  it('gives a row that takes the slot of a line that left the buffer nothing of what the DOM said of that line: a line of ASCII is its characters over the columns, and a line with a tab is asked to be measured as any is', () => {
    // 4 rows are 4 slots: the fifth entry takes the slot of the first, and the sixth the slot of the second.
    const { layout, push, buffer } = world(4);
    const tabbed = (n: number) => line(n, `a\t${'x'.repeat(200)}`);
    push(tabbed(1));
    push(tabbed(2));
    layout.measure(0, tabbed(1), 18 * 9);
    layout.measure(1, tabbed(2), 18 * 7);
    push(lineOf(5, 3));
    push(lineOf(5, 4));
    const plain = lineOf(5, 5);
    const wide = tabbed(6);
    push(plain);
    push(wide);
    expect(buffer.first).toBe(3);
    // The rows of `plain` are one, and the rows of `wide` are the three its 202 characters make at 80 columns: not the nine and the seven the DOM said of the lines that were in their slots.
    expect(layout.shape(plain)).toMatchObject({ rows: 1, height: 24, measure: false });
    expect(layout.shape(wide)).toMatchObject({ rows: 3, height: 60, measure: true });
    expect(layout.heightAt(2)).toBe(24);
    expect(layout.heightAt(3)).toBe(60);
  });

  it('keeps what it holds of each line in a slot of its own when the capacity passes a power of two: the lines that come after a line with a tab, 128 ordinals apart, do not wipe what the DOM said of it', () => {
    // 100 rows are 128 slots, and 300 are 512: a line and the line 128 after it share a slot in the ring of 128 and no slot in the ring of 512.
    const { layout, push, buffer, everyRow } = world(100);
    const tabbed = line(1, `a\t${'x'.repeat(200)}`);
    push(tabbed);
    for (let n = 2; n <= 100; n += 1) {
      push(lineOf(5, n));
    }

    buffer.resize(300);
    expect(layout.grow(300)).toBe(true);
    layout.rebuild(buffer, everyRow, true);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 3, measure: true });
    layout.measure(0, tabbed, 18 * 9);
    for (let n = 101; n <= 260; n += 1) {
      push(lineOf(5, n));
    }

    expect(buffer.first).toBe(1);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 9, height: 24 + 8 * 18, measure: false });
    expect(layout.heightAt(0)).toBe(24 + 8 * 18);
  });

  it('is built by a start, each entry told in order and a finish, as `rebuild` builds it: the same rows and cap, and the buffer read once, in the second pass, when the rows do not fit', () => {
    const make = () => {
      const world300 = world(300, { maxHeight: 200_000 });
      for (let n = 1; n <= 300; n += 1) {
        world300.push(lineOf(1600, n));
      }

      world300.layout.setMetrics({ ...GEOMETRY, width: 320 });
      return world300;
    };

    const whole = make();
    whole.layout.rebuild(whole.buffer, whole.everyRow, true);
    const told = make();
    let reads = 0;
    told.layout.begin(300, true);
    for (let position = 0; position < 300; position += 1) {
      told.layout.place(told.buffer.at(position), true);
    }

    told.layout.finish(
      {
        length: 300,
        at: (index) => {
          reads += 1;
          return told.buffer.at(index);
        },
      },
      told.everyRow,
    );
    expect(told.layout.cap).toBe(35);
    expect(told.layout.cap).toBe(whole.layout.cap);
    expect(told.layout.total).toBe(whole.layout.total);
    expect(told.heights()).toEqual(whole.heights());
    expect(reads).toBe(300);
  });

  it('reads the buffer not at all in its finish when the rows fit', () => {
    const { layout, push, buffer, everyRow } = world(20);
    for (let n = 1; n <= 10; n += 1) {
      push(lineOf(1000, n));
    }

    let reads = 0;
    layout.begin(10, false);
    for (let position = 0; position < 10; position += 1) {
      layout.place(buffer.at(position), true);
    }

    layout.finish(
      {
        length: 10,
        at: (index) => {
          reads += 1;
          return buffer.at(index);
        },
      },
      everyRow,
    );
    expect(reads).toBe(0);
    expect(layout.total).toBe(10 * (24 + 12 * 18));
  });

  it('forgets everything on reset', () => {
    const { layout, push } = world(4);
    push(lineOf(100, 1));
    layout.reset();
    expect(layout.total).toBe(0);
  });
});

describe('a line of more than 50 rows', () => {
  it('shows 50 rows and a control after them: the 51st row is where "Show more" is', () => {
    const { layout, push } = world(4);
    push(lineOf(4000, 1));
    push(lineOf(4001, 2));
    const whole = layout.shape(lineOf(4000, 1));
    expect(whole).toMatchObject({ rows: 50, control: undefined, height: 906, cut: 0 });
    const cut = layout.shape(lineOf(4001, 2));
    expect(cut).toMatchObject({ rows: 50, control: 'more', height: 924 });
    // Only the first 50 rows of the line are drawn: 50 rows of 80 characters, however long the line.
    expect(cut.cut).toBe(4000);
    expect(layout.heightAt(1)).toBe(924);
  });

  it('draws no more than the cut of a line of a million characters: 4,000 of them', () => {
    const { layout, push } = world(4);
    const big = lineOf(1_048_576, 1);
    push(big);
    expect(layout.shape(big)).toMatchObject({ rows: 50, control: 'more', height: 924, cut: 4000 });
  });

  it('is expanded by its own control, drawn whole under a control that says "Show less", and cut again by it', () => {
    const { layout, push } = world(4);
    const long = lineOf(8000, 1);
    push(long);
    expect(layout.toggle(0, long)).toBe('toggled');
    expect(layout.shape(long)).toMatchObject({
      rows: 100,
      control: 'less',
      height: 24 + 99 * 18 + 18,
      cut: 0,
    });
    expect(layout.heightAt(0)).toBe(24 + 99 * 18 + 18);
    expect(layout.total).toBe(24 + 99 * 18 + 18);
    expect(layout.toggle(0, long)).toBe('toggled');
    expect(layout.shape(long)).toMatchObject({ rows: 50, control: 'more', height: 924 });
    expect(layout.total).toBe(924);
  });

  it('keeps its expansion through a build again and a change of width, and loses it with the line', () => {
    const { layout, push, buffer, everyRow } = world(2);
    const long = lineOf(8000, 1);
    push(long);
    layout.toggle(0, long);
    expect(layout.expandedCount).toBe(1);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.shape(long).control).toBe('less');
    layout.setMetrics({ ...GEOMETRY, width: 480 });
    layout.rebuild(buffer, everyRow, false);
    expect(layout.shape(long)).toMatchObject({ rows: 134, control: 'less' });
    push(lineOf(10, 2));
    expect(layout.expandedCount).toBe(1);
    push(lineOf(10, 3));
    expect(layout.expandedCount).toBe(0);
  });

  it('is not made a control of by an expansion that was kept for a line that fits again', () => {
    const { layout, push, buffer, everyRow } = world(2);
    const long = lineOf(4100, 1);
    push(long);
    layout.toggle(0, long);
    layout.setMetrics({ ...GEOMETRY, width: 1200 });
    layout.rebuild(buffer, everyRow, false);
    expect(layout.shape(long)).toMatchObject({ rows: 28, control: undefined, cut: 0 });
    layout.setMetrics(GEOMETRY);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.shape(long).control).toBe('less');
  });
});

describe('a line whose rows are said by the DOM', () => {
  const wide = (n: number, characters = 100) => line(n, `日本語 ${'x'.repeat(characters)}`);

  it('has no measure asked of a line made of one-cell characters, nor of any line while no width is known', () => {
    const { layout, push } = world(4);
    const plain = lineOf(500, 1);
    push(plain);
    expect(layout.shape(plain).measure).toBe(false);
    const fresh = new WrapLayout(4);
    const unknown = wide(1);
    fresh.append(unknown, true, undefined);
    expect(fresh.shape(unknown).measure).toBe(false);
  });

  it('has a measure asked once: the rows the DOM says are the rows, and nothing is asked again', () => {
    const { layout, push } = world(4);
    const tabbed = line(1, `a\tb ${'x'.repeat(100)}`);
    push(tabbed);
    // Estimated from its characters until it is measured: 104 characters at 80 columns.
    expect(layout.shape(tabbed)).toMatchObject({ rows: 2, height: 42, measure: true });
    // The DOM drew it in four rows of 18 px.
    expect(layout.measure(0, tabbed, 72)).toBe(true);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 4, height: 78, measure: false });
    expect(layout.heightAt(0)).toBe(78);
    expect(layout.total).toBe(78);
    // What it said is the same as was estimated: the height does not change, and nothing is asked again.
    const same = line(2, `a\tb ${'x'.repeat(100)}`);
    push(same);
    expect(layout.measure(1, same, 36)).toBe(false);
    expect(layout.shape(same)).toMatchObject({ rows: 2, measure: false });
  });

  it('is measured at the nearest whole row: a face with a fallback glyph can be a fraction of a pixel off', () => {
    const { layout, push } = world(4);
    const emoji = line(1, 'deploy \u{1F680} done');
    push(emoji);
    layout.measure(0, emoji, 18.4);
    expect(layout.shape(emoji).rows).toBe(1);
    expect(layout.measure(0, emoji, 0)).toBe(false);
  });

  it('is as tall as the DOM says, taller than its count made it: a wide line of 3,000 characters is 38 rows by count and 75 as drawn, so it is cut and has its control, and expanded it is measured again', () => {
    const { layout, push } = world(4);
    const drawn = line(1, '日'.repeat(3000));
    push(drawn);
    expect(layout.shape(drawn)).toMatchObject({ rows: 38, control: undefined, measure: true });
    // The text takes 75 rows of 18 px (its scroll height: the block is clipped to the 38 that were estimated, and its box would say so).
    expect(layout.measure(0, drawn, 75 * 18)).toBe(true);
    expect(layout.shape(drawn)).toMatchObject({
      rows: 50,
      control: 'more',
      height: 924,
      measure: false,
    });
    expect(layout.toggle(0, drawn)).toBe('toggled');
    expect(layout.shape(drawn)).toMatchObject({ rows: 38, control: undefined, measure: true });
    // Expanded and drawn whole it is 75 rows again, which is a line that is cut with its control "Show less".
    expect(layout.measure(0, drawn, 75 * 18)).toBe(true);
    expect(layout.shape(drawn)).toMatchObject({
      rows: 75,
      control: 'less',
      height: 24 + 74 * 18 + 18,
      measure: false,
    });
  });

  it('is not asked again when the filter builds the rows again, and is when the columns change, because its rows were for another width', () => {
    const { layout, push, buffer, everyRow } = world(4);
    const tabbed = line(1, `a\tb ${'x'.repeat(100)}`);
    push(tabbed);
    layout.measure(0, tabbed, 72);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 4, measure: false });
    const epoch = layout.epoch;
    layout.setMetrics({ ...GEOMETRY, width: 400 });
    layout.rebuild(buffer, everyRow, false);
    expect(layout.epoch).toBeGreaterThan(epoch);
    expect(layout.shape(tabbed)).toMatchObject({ rows: 3, measure: true });
  });

  it('has its rows asked again when it is expanded or cut, because the text that is drawn is another text', () => {
    const { layout, push } = world(4);
    const long = line(1, `日 ${'x'.repeat(9000)}`);
    push(long);
    // 9,002 characters at 80 columns are 113 rows, so it is cut: the DOM is given the first 2 x 4,000 characters, and says how tall they are.
    expect(layout.shape(long)).toMatchObject({
      rows: 50,
      control: 'more',
      cut: 8000,
      measure: true,
    });
    layout.measure(0, long, 100 * 18);
    expect(layout.shape(long)).toMatchObject({ rows: 50, control: 'more', measure: false });
    layout.toggle(0, long);
    expect(layout.shape(long)).toMatchObject({ rows: 113, control: 'less', cut: 0, measure: true });
    layout.measure(0, long, 120 * 18);
    expect(layout.shape(long)).toMatchObject({ rows: 120, control: 'less', measure: false });
  });

  it('still has a control when what it drew is shorter than the line: a line that is mostly marks that take no room is cut by its characters', () => {
    const { layout, push } = world(4);
    const marks = line(1, `e${'\u0301'.repeat(9000)}`);
    push(marks);
    layout.measure(0, marks, 18 * 3);
    expect(layout.shape(marks)).toMatchObject({ rows: 3, control: 'more', measure: false });
  });
});

describe('where a character of a line is', () => {
  it('is in the row its place over the columns says, for a line of one-cell characters; the line draws all its characters unless it is cut', () => {
    const { layout, push } = world(4);
    const short = lineOf(300, 1);
    push(short);
    expect(layout.rowOf(short, 0)).toBe(0);
    expect(layout.rowOf(short, 79)).toBe(0);
    expect(layout.rowOf(short, 80)).toBe(1);
    expect(layout.rowOf(short, 299)).toBe(3);
    expect(layout.drawn(short)).toBe(300);
    expect(layout.lineHeight).toBe(18);
  });

  it('is in the last row that is drawn when it is past what a line that is cut draws, and in its own row once the line is expanded', () => {
    const { layout, push } = world(4);
    const long = lineOf(8000, 1);
    push(long);
    expect(layout.drawn(long)).toBe(4000);
    expect(layout.rowOf(long, 3999)).toBe(49);
    expect(layout.rowOf(long, 7999)).toBe(49);
    expect(layout.toggle(0, long)).toBe('toggled');
    expect(layout.drawn(long)).toBe(8000);
    expect(layout.rowOf(long, 7999)).toBe(99);
  });

  it('is in proportion to the characters for a line the DOM measured, whose rows are not its characters over the columns', () => {
    const { layout, push } = world(4);
    const wide = line(1, '日'.repeat(1000));
    push(wide);
    // 1,000 characters are 13 rows by count at 80 columns, and the DOM drew them in 50.
    layout.measure(0, wide, 50 * 18);
    expect(layout.rowOf(wide, 0)).toBe(0);
    expect(layout.rowOf(wide, 500)).toBe(25);
    expect(layout.rowOf(wide, 999)).toBe(49);
  });

  it('is in the first row while no width is known', () => {
    const fresh = new WrapLayout(4);
    const unknown = lineOf(500, 1);
    fresh.append(unknown, true, undefined);
    expect(fresh.rowOf(unknown, 400)).toBe(0);
  });
});

describe('the height the list can scroll', () => {
  it('is kept under a bound: when the rows are taller than it, a line that is cut shows the most rows that fit, and the rows are built again', () => {
    // A bound of 6,000 px, and ten lines of 100 rows each: 924 px a line is 9,240 px. At 32 rows a line is 24 + 32 x 18 = 600 px, and ten of them are the bound.
    const { layout, push, buffer, everyRow } = world(10, { maxHeight: 6000 });
    for (let n = 1; n <= 10; n += 1) {
      push(lineOf(8000, n));
    }

    expect(layout.total).toBe(9240);
    expect(layout.tooTall).toBe(true);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.cap).toBe(32);
    expect(layout.total).toBe(6000);
    expect(layout.tooTall).toBe(false);
    expect(layout.shape(lineOf(8000, 1)).rows).toBe(32);
  });

  it('is left as it is when the rows fit', () => {
    const { layout, push, buffer, everyRow } = world(10, { maxHeight: 6000 });
    push(lineOf(8000, 1));
    expect(layout.tooTall).toBe(false);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.cap).toBe(50);
    expect(layout.total).toBe(924);
  });

  it('never drops the cap under one row, whatever the bound', () => {
    const { layout, push, buffer, everyRow } = world(10, { maxHeight: 10 });
    push(lineOf(8000, 1));
    expect(layout.tooTall).toBe(true);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.cap).toBe(1);
    expect(layout.tooTall).toBe(false);
    expect(layout.shape(lineOf(8000, 1))).toMatchObject({ rows: 1, control: 'more', height: 42 });
  });

  it('refuses an expansion that would take the rows past the bound, and says so', () => {
    // Cut, the line is 924 px; drawn whole it is 1,824, and the bound is 1,000.
    const { layout, push } = world(4, { maxHeight: 1000 });
    const long = lineOf(8000, 1);
    push(long);
    expect(layout.shape(long).refused).toBe(false);
    expect(layout.toggle(0, long)).toBe('refused');
    expect(layout.shape(long)).toMatchObject({ control: 'more', refused: true });
    expect(layout.total).toBe(924);
    // Asked again it is refused again, and a line that is not cut is not a line the control is asked of.
    expect(layout.toggle(0, long)).toBe('refused');
    const short = lineOf(10, 2);
    push(short);
    expect(layout.toggle(1, short)).toBe('none');
    expect(layout.shape(short).refused).toBe(false);
  });

  it('forgets a refusal when the rows change in any way: another line expanded or cut, the rows built again, the log cleared', () => {
    // 8,000 characters (924 px cut, 1,824 whole) and 4,081 (52 rows: 924 cut, 960 whole), under a bound of 2,000: the first cannot be expanded and the second can.
    const { layout, push, buffer, everyRow } = world(4, { maxHeight: 2000 });
    const refused = lineOf(8000, 1);
    const other = lineOf(4081, 2);
    push(refused);
    push(other);
    expect(layout.toggle(0, refused)).toBe('refused');
    expect(layout.toggle(1, other)).toBe('toggled');
    expect(layout.shape(refused).refused).toBe(false);
    expect(layout.toggle(0, refused)).toBe('refused');
    layout.rebuild(buffer, everyRow, false);
    expect(layout.shape(refused).refused).toBe(false);
    expect(layout.toggle(0, refused)).toBe('refused');
    layout.reset();
    expect(layout.shape(refused).refused).toBe(false);
  });

  it('starts again from 50 rows at every build: the cap that a narrow width lowered is not kept for a wide one', () => {
    // Eight lines of 2,000 characters: 25 rows at 80 columns (456 px each, 3,648 together) and 200 at 10, where a line is cut and 8 x (24 + 18 x cap) must fit 3,700 px: 24 rows.
    const { layout, push, buffer, everyRow } = world(10, { maxHeight: 3700 });
    for (let n = 1; n <= 8; n += 1) {
      push(lineOf(2000, n));
    }

    layout.rebuild(buffer, everyRow, false);
    expect(layout.cap).toBe(50);
    layout.setMetrics({ ...GEOMETRY, width: 80 });
    layout.rebuild(buffer, everyRow, false);
    expect(layout.cap).toBe(24);
    expect(layout.total).toBe(8 * 456);
    layout.setMetrics(GEOMETRY);
    layout.rebuild(buffer, everyRow, false);
    expect(layout.cap).toBe(50);
    expect(layout.shape(lineOf(2000, 1))).toMatchObject({
      rows: 25,
      control: undefined,
      height: 456,
    });
    expect(layout.total).toBe(8 * 456);
  });

  it('counts a line that is expanded as it is, whatever the cap: only the lines that are cut give rows up', () => {
    // A is expanded at 80 columns (1,824 px of 100 rows); at 40 it is 200 rows and 3,624 px, and the three lines that are cut give up what they must: 3,624 + 3 x (24 + 18 x cap) fit 5,000 px at 24 rows.
    const { layout, push, buffer, everyRow } = world(4, { maxHeight: 5000 });
    const first = lineOf(8000, 1);
    push(first);
    expect(layout.toggle(0, first)).toBe('toggled');
    for (let n = 2; n <= 4; n += 1) {
      push(lineOf(8000, n));
    }

    expect(layout.total).toBe(1824 + 3 * 924);
    layout.setMetrics({ ...GEOMETRY, width: 320 });
    layout.rebuild(buffer, everyRow, false);
    expect(layout.cap).toBe(24);
    expect(layout.shape(first)).toMatchObject({ rows: 200, control: 'less' });
    expect(layout.shape(lineOf(8000, 2))).toMatchObject({ rows: 24, control: 'more' });
    expect(layout.total).toBe(3624 + 3 * 456);
  });

  describe('the cap', () => {
    type Spec = { readonly text: string; readonly said?: number };

    /** How high the rows of `specs` are together at `cap`, from the rule alone: a line is cut when it has more rows than the cap or more characters than 50 rows hold, shows `cap` of its rows then, and a control line after them. */
    function totalAt(specs: readonly Spec[], columns: number, cap: number): number {
      let total = 0;
      for (const spec of specs) {
        const rows = spec.said ?? Math.max(1, Math.ceil(spec.text.length / columns));
        const wide = /[^\x20-\x7e]/.test(spec.text);
        const cut = rows > cap || spec.text.length > 50 * columns * (wide ? 2 : 1);
        total += 24 + ((cut ? Math.min(rows, cap) : rows) - 1) * 18 + (cut ? 18 : 0);
      }

      return total;
    }

    /** The most rows a line that is cut shows, for the rows to fit `bound`: counted over every cap, from 50 down, and never less than one. */
    function fittingCap(specs: readonly Spec[], columns: number, bound: number): number {
      for (let cap = 50; cap > 1; cap -= 1) {
        if (totalAt(specs, columns, cap) <= bound) {
          return cap;
        }
      }

      return 1;
    }

    /** Lines of 1 to 9,000 characters, from a generator that is the same every run: one in six is wide, and the DOM said its rows (some of them fewer than its characters make: marks that take no room). */
    function specsOf(count: number): Spec[] {
      let seed = 12345;
      const next = () => {
        seed = (seed * 1103515245 + 12345) % 2147483648;
        return seed;
      };

      return Array.from({ length: count }, (_, index) => {
        const characters = 1 + (next() % 9000);
        if (index % 6 !== 0) {
          return { text: 'x'.repeat(characters) };
        }

        return {
          text: `日${'y'.repeat(characters - 1)}`,
          said: 1 + (next() % (2 * Math.ceil(characters / 20))),
        };
      });
    }

    it('is the largest under which the rows fit, whatever the lines and the bound: what a count over every cap says', () => {
      const specs = specsOf(90);
      const widest = totalAt(specs, 20, 50);
      for (const fraction of [1.2, 1, 0.9, 0.6, 0.3, 0.1, 0.03, 0.001]) {
        const bound = Math.max(1, Math.round(fraction * widest));
        const { layout, push, buffer, everyRow } = world(specs.length, { maxHeight: bound });
        specs.forEach((spec, index) => {
          push(line(index + 1, spec.text));
        });
        // 20 columns, and what the DOM said of the lines it measured at them.
        layout.setMetrics({ ...GEOMETRY, width: 160 });
        specs.forEach((spec, index) => {
          if (spec.said !== undefined) {
            layout.measure(index, line(index + 1, spec.text), spec.said * 18);
          }
        });
        layout.rebuild(buffer, everyRow, false);
        const expected = fittingCap(specs, 20, bound);
        expect(layout.cap, `at ${String(fraction)} of the rows at 50`).toBe(expected);
        expect(layout.total, `at ${String(fraction)} of the rows at 50`).toBe(
          totalAt(specs, 20, expected),
        );
        expect(layout.tooTall).toBe(false);
      }
    });

    it('is chosen in one pass over the buffer and the rows built in a second, however many caps it had to try: 300 lines of 40 rows, where each step of a loop that lowered the cap by one changed no height', () => {
      const { layout, push, buffer, everyRow } = world(300, { maxHeight: 200_000 });
      for (let n = 1; n <= 300; n += 1) {
        push(lineOf(1600, n));
      }

      // 20 rows a line at 80 columns, 366 px: 109,800 px, which fits. At 40 columns it is 40 rows and 726 px: 217,800 px, and the most rows that fit are 35 (300 x (24 + 18 x 35) = 196,200).
      let reads = 0;
      const counted = {
        length: buffer.length,
        at: (index: number) => {
          reads += 1;
          return buffer.at(index);
        },
      };
      layout.rebuild(counted, everyRow, false);
      expect(reads).toBe(300);
      expect(layout.cap).toBe(50);
      layout.setMetrics({ ...GEOMETRY, width: 320 });
      reads = 0;
      layout.rebuild(counted, everyRow, false);
      expect(layout.cap).toBe(35);
      expect(layout.total).toBe(196_200);
      expect(reads).toBeLessThanOrEqual(600);
    });
  });
});
