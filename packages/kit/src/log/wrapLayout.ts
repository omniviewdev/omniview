// The layout of a wrapped log list (LOGS-MS D11, MNR-L1): one height for each row the buffer holds, kept in a prefix-sum index (`HeightIndex`) that mirrors the buffer one row for one
// entry, so that the model can ask how far down a row is and which row is at an offset in O(log n), and a row can ask how tall it is and whether it is cut.
//
// Where a height comes from. A marker is one row. A line is monospace text that breaks anywhere: its rows are its characters over the columns of the message cell (`wrapRows`), computed, never measured. A line that
// holds a character that is not one cell wide (a tab, a wide or a combining character, anything but the printable ASCII: found once, when the line is appended) has its rows said by the DOM when it first mounts,
// and those rows are the line's until the columns change or the line is expanded or cut. A line shows 50 rows at most and ends in a control that expands that one line, and the expansion is kept for as long as the line is in the buffer. When the rows
// would be taller than an engine scrolls, a line that is cut shows fewer: the cap starts again from 50 at every build of the rows and is the largest under which they fit (`rebuild`).
//
// What it keeps for each entry the buffer holds, by the entry's ordinal in a ring of slots: whether its characters are all one cell, and the rows the DOM said. A row the filter hides is in the index with a height of 0, so a change of filter
// is a build of the index again in one pass, and an offset is never in it.
import { HeightIndex, slotsFor } from './heightIndex';
import type { LineEntry, LogEntry } from './types';
import {
  columnsOf,
  everyCharacterIsOneCell,
  visualRows,
  WRAP_MAX_HEIGHT,
  WRAP_MAX_ROWS,
  wrappedHeight,
} from './wrapRows';

/** A sum of heights is the bound by this much of a px at most: the heights are doubles, and a row of a density that is not a whole px sums in another order than the count of the cap does. */
const HEIGHT_EPSILON = 1e-6;

/** What the list measures: a line of the message and a character cell, in px, and the width of the message cell. */
export type WrapMetrics = {
  readonly lineHeight: number;
  readonly cellWidth: number;
  readonly width: number;
};

/** The control of a line that is cut: "Show more" while it is cut, "Show less" while it is drawn whole. */
export type RowControl = 'more' | 'less';

/** What a mounted row needs of its layout. */
export type RowShape = {
  /** The height of the row, in px: the index's. */
  readonly height: number;
  /** The rows of text it draws. */
  readonly rows: number;
  readonly control: RowControl | undefined;
  /** The reader asked to expand the line and the content would pass what an engine scrolls: the line stays cut, and the row says why. It stays until the rows change in any way. */
  readonly refused: boolean;
  /** The characters of the line to draw while it is cut; 0 draws all of it. */
  readonly cut: number;
  /** The row says its rows to the model when it mounts: its text holds a character that is not one cell wide, and nobody has measured it at this width. */
  readonly measure: boolean;
};

/** What the control of a line did: it expanded the line or cut it again, it was refused (the expansion would pass what an engine scrolls), or the line is not cut and has no control. */
export type ToggleResult = 'toggled' | 'refused' | 'none';

export type WrapLayoutOptions = {
  /** The most px of rows (default `WRAP_MAX_HEIGHT`). */
  readonly maxHeight?: number | undefined;
};

/** The entries of a buffer, oldest first. */
export type EntryList = { readonly length: number; readonly at: (index: number) => LogEntry };

export class WrapLayout {
  private readonly index: HeightIndex;
  private readonly maxHeight: number;
  private mask: number;
  /** For each slot of the ring, by the ordinal of the entry in it: 1 when the line holds a character that is not one cell wide. */
  private wide: Uint8Array;
  /** For each slot, the rows the DOM said of the line in it, 0 for none. */
  private measured: Uint32Array;
  private readonly expanded = new Set<number>();
  private readonly metrics = { rowHeight: 24, lineHeight: 18 };
  private cellWidth = 0;
  private columnCount = 0;
  private rowCap = WRAP_MAX_ROWS;
  /**
   * What a build of the rows counted for the cap, by the cap from 1 to 50 (a difference array: `capConstant[c]` and `capSlope[c]` are what the rows gain at cap `c` over the rows at cap `c - 1`): the lines of text the rows hold beyond their first,
   * as a constant and as a multiple of the cap, and how many rows show. A line that is cut shows `min(rows, cap)` rows and a control, so it is a multiple of the cap for the caps under its rows and a constant above them.
   */
  private readonly capConstant = new Float64Array(WRAP_MAX_ROWS + 2);
  private readonly capSlope = new Float64Array(WRAP_MAX_ROWS + 2);
  private shownRows = 0;
  /** A build that is told its entries one at a time (`begin`, `place`) looks at the lines for characters that are not one cell wide. */
  private scanning = false;
  /** The ordinal of the line whose expansion was refused last, 0 for none: its row says why, until the rows change in any way. */
  private refusedN = 0;
  private era = 1;
  private builds = 0;

  constructor(capacity: number, options: WrapLayoutOptions = {}) {
    this.index = new HeightIndex(capacity);
    this.maxHeight = options.maxHeight ?? WRAP_MAX_HEIGHT;
    const slots = slotsFor(capacity);
    this.mask = slots - 1;
    this.wide = new Uint8Array(slots);
    this.measured = new Uint32Array(slots);
  }

  /** The whole character cells of the message cell: 0 until the list has measured them. */
  get columns(): number {
    return this.columnCount;
  }

  /** The rows a line that is cut shows: 50 unless the content would be taller than the engines scroll. */
  get cap(): number {
    return this.rowCap;
  }

  /** A number that moves when what the DOM said of the lines is no longer true (the columns, the cell or the line height changed): a row that was told it need not measure is told again. */
  get epoch(): number {
    return this.era;
  }

  /** How many times the rows have been built again in one pass. */
  get rebuilds(): number {
    return this.builds;
  }

  /** The content is taller than the engines scroll, and a line that is cut can still show fewer rows (lines were added): the model builds the rows again, which chooses the cap that fits. */
  get tooTall(): boolean {
    return this.index.total > this.maxHeight + HEIGHT_EPSILON && this.rowCap > 1;
  }

  /** How high all the rows are, in px. */
  get total(): number {
    return this.index.total;
  }

  /** The height of a marker, and of a row of one line of text: the density's row. */
  get markerHeight(): number {
    return this.metrics.rowHeight;
  }

  /** The height of a line of the message text, in px: what each row of a line adds after the first. */
  get lineHeight(): number {
    return this.metrics.lineHeight;
  }

  /** How many lines are expanded. */
  get expandedCount(): number {
    return this.expanded.size;
  }

  // ---- what the list measures ----

  /** The density's row height changed: true when the rows are to be built again. */
  setRowHeight(height: number): boolean {
    if (!(height > 0) || height === this.metrics.rowHeight) {
      return false;
    }

    this.metrics.rowHeight = height;
    return true;
  }

  /**
   * The list measured the message cell. True when the rows are to be built again: the columns moved (a width that moves by less than a cell changes no row), or the cell or the line height did. What the DOM said of lines
   * was for the old columns, so it is forgotten, and a row that held it is asked again (`epoch`). A measure with no width or no cell is no measure: a list that is hidden (`display: none`) or not laid out yet says it, and the layout stays
   * as it was, rows, what the DOM said of its lines and columns, so that a list that is shown again as it was is not built again and its reader is not moved. A list that was never told a width has no columns (0).
   */
  setMetrics({ lineHeight, cellWidth, width }: WrapMetrics): boolean {
    if (!(width > 0) || !(cellWidth > 0)) {
      return false;
    }

    const columns = columnsOf(width, cellWidth);
    const line = lineHeight > 0 ? lineHeight : this.metrics.lineHeight;
    const changed =
      columns !== this.columnCount ||
      line !== this.metrics.lineHeight ||
      cellWidth !== this.cellWidth;
    this.columnCount = columns;
    this.cellWidth = cellWidth;
    this.metrics.lineHeight = line;
    if (changed) {
      this.era += 1;
      this.measured.fill(0);
    }

    return changed;
  }

  // ---- keeping the index with the buffer ----

  /**
   * The buffer took `entry` as its newest, and gave back `evicted` when that pushed its oldest out: the index takes a row at its tail and gives up the one at its head. `shows` is whether the list shows the entry (a row the
   * filter hides takes no room). Returns how many px left the head.
   */
  append(entry: LogEntry, shows: boolean, evicted: LogEntry | undefined): number {
    let removed = 0;
    if (evicted !== undefined) {
      removed = this.index.shift(1);
      if (this.expanded.size > 0) {
        this.expanded.delete(evicted.n);
      }
    }

    const slot = entry.n & this.mask;
    this.measured[slot] = 0;
    if (entry.kind === 'line') {
      this.wide[slot] = everyCharacterIsOneCell(entry.text) ? 0 : 1;
      this.index.push(shows ? this.heightOfLine(entry) : 0);
    } else {
      this.index.push(shows ? this.metrics.rowHeight : 0);
    }

    return removed;
  }

  /** The buffer gave up its oldest entries because its capacity went down: the rows go, and with them the expansion of each line. Returns how many px left the head. */
  evict(entries: readonly LogEntry[]): number {
    const removed = this.index.shift(entries.length);
    if (this.expanded.size > 0) {
      for (const entry of entries) {
        this.expanded.delete(entry.n);
      }
    }

    return removed;
  }

  /**
   * The buffer's capacity went up. True when the slots of its ring are another set (the capacity passed a power of two, so an ordinal is in another slot): what the layout kept for the lines is gone, and the rows must be built again, with `scan`, which finds
   * the wide characters again. False when they are the same set: no row is another, and nothing is to be built or scanned.
   */
  grow(capacity: number): boolean {
    this.index.grow(capacity);
    const slots = slotsFor(capacity);
    if (slots - 1 === this.mask) {
      return false;
    }

    this.mask = slots - 1;
    this.wide = new Uint8Array(slots);
    this.measured = new Uint32Array(slots);
    return true;
  }

  /**
   * Builds the rows again from the buffer: each entry is asked once whether the list shows it. The heights come from the columns, the line height and the density as they are now and from what the DOM said of each line; with `scan` the lines are
   * looked at for characters that are not one cell wide, which is done once, when a line is appended (so not again for a change of columns or of filter). The cap of a line that is cut starts again from 50. When the rows are then taller than the
   * engines scroll, the same pass has counted what they would be at each cap, a line that is expanded as it is and a line that is cut by its rows (`count`), and the rows are built again at the largest cap that fits: two passes over the buffer at most,
   * whatever the cap comes to, and one when the rows fit.
   */
  rebuild(list: EntryList, shows: (entry: LogEntry) => boolean, scan: boolean): void {
    this.begin(list.length, scan);
    for (let position = 0; position < list.length; position += 1) {
      const entry = list.at(position);
      this.place(entry, shows(entry));
    }

    this.finish(list, shows);
  }

  /**
   * Starts a build of the rows for a caller that is told its entries one at a time, in a pass over the buffer that it makes for another purpose (the index of the view, which a change of what shows builds in the same pass): `length` entries follow,
   * the oldest first, each told to `place` with whether the list shows it, and `finish` ends the build. `rebuild` is the three.
   */
  begin(length: number, scan: boolean): void {
    this.builds += 1;
    this.refusedN = 0;
    this.rowCap = WRAP_MAX_ROWS;
    this.capConstant.fill(0);
    this.capSlope.fill(0);
    this.shownRows = 0;
    this.scanning = scan;
    this.index.begin(length);
  }

  /** The next entry of the buffer of a build that `begin` started, and whether the list shows it: its row is made at the cap of 50, and counted for the cap that fits. */
  readonly place = (entry: LogEntry, shown: boolean): void => {
    if (entry.kind !== 'line') {
      if (shown) {
        this.shownRows += 1;
      }

      this.index.next(shown ? this.metrics.rowHeight : 0);
      return;
    }

    if (this.scanning) {
      this.wide[entry.n & this.mask] = everyCharacterIsOneCell(entry.text) ? 0 : 1;
    }

    if (!shown) {
      this.index.next(0);
      return;
    }

    this.count(entry);
    this.index.next(this.heightOfLine(entry));
  };

  /**
   * Ends a build that `begin` started, after every entry was told to `place`: the sums are made. When the rows are taller than the engines scroll the cap is the largest under which they fit, and the rows are built again at it, by one more pass over
   * `list`, asking `shows` for each entry; when they fit, `list` is not read.
   */
  finish(list: EntryList, shows: (entry: LogEntry) => boolean): void {
    this.index.end();
    if (this.index.total <= this.maxHeight + HEIGHT_EPSILON) {
      return;
    }

    const cap = this.fittingCap();
    if (cap === this.rowCap) {
      return;
    }

    this.rowCap = cap;
    this.index.rebuild(list.length, (position) => {
      const entry = list.at(position);
      if (!shows(entry)) {
        return 0;
      }

      return entry.kind === 'line' ? this.heightOfLine(entry) : this.metrics.rowHeight;
    });
  }

  /** Forgets every row, and the expansions: the log was cleared. The cap of a line that is cut is 50 again. */
  reset(): void {
    this.index.clear();
    this.expanded.clear();
    this.measured.fill(0);
    this.rowCap = WRAP_MAX_ROWS;
    this.refusedN = 0;
  }

  // ---- what a row says ----

  /** What a mounted row needs: its height, the rows of text it draws, its control, the characters it draws while it is cut, and whether it is to be measured. */
  shape(entry: LineEntry): RowShape {
    const slot = entry.n & this.mask;
    const rows = this.textRows(entry);
    const cut = this.isCut(entry, rows);
    const open = cut && this.isOpen(entry);
    const shown = cut && !open ? Math.min(rows, this.rowCap) : rows;
    const wide = this.wide[slot] === 1;
    return {
      height: wrappedHeight(shown, cut, this.metrics),
      rows: shown,
      control: cut ? (open ? 'less' : 'more') : undefined,
      refused: cut && !open && this.refusedN === entry.n,
      cut: cut && !open ? this.cutAt(wide) : 0,
      measure: wide && this.columnCount > 0 && (this.measured[slot] ?? 0) === 0,
    };
  }

  /**
   * The DOM said how tall the text of the line at `position` is, in px: the scroll height of the block that holds it, which is what the text takes and not what its box was clipped to (the text, not the row: a row that is cut holds the control as well). It is
   * the nearest whole row, and it is the line's rows until the columns change or the line is expanded or cut. True when that changed the row's height.
   */
  measure(position: number, entry: LineEntry, textHeight: number): boolean {
    if (!(textHeight > 0)) {
      return false;
    }

    this.measured[entry.n & this.mask] = Math.max(
      1,
      Math.round(textHeight / this.metrics.lineHeight),
    );
    return this.heighten(position, entry);
  }

  /**
   * Expands the line at `position` when it is cut, and cuts it again when it is expanded: its height is then the one the same arithmetic gives, and what the DOM said of the text it drew before is not true of the text it draws now. An expansion that
   * would take the content past the bound is refused, and the line stays cut (`refused` in its shape, until the rows change in any way); a line that is not cut has no control (`none`).
   */
  toggle(position: number, entry: LineEntry): ToggleResult {
    const before = this.index.heightAt(position);
    if (before === 0 || !this.isCut(entry, this.textRows(entry))) {
      return 'none';
    }

    const slot = entry.n & this.mask;
    const said = this.measured[slot] ?? 0;
    const wasOpen = this.isOpen(entry);
    if (wasOpen) {
      this.expanded.delete(entry.n);
    } else {
      this.expanded.add(entry.n);
    }

    this.measured[slot] = 0;
    const after = this.heightOfLine(entry);
    if (!wasOpen && this.index.total - before + after > this.maxHeight + HEIGHT_EPSILON) {
      this.expanded.delete(entry.n);
      this.measured[slot] = said;
      this.refusedN = entry.n;
      return 'refused';
    }

    this.refusedN = 0;
    this.index.set(position, after);
    return 'toggled';
  }

  // ---- where the rows are ----

  /** The height of the row at `position` (from the oldest entry the buffer holds), in px. */
  heightAt(position: number): number {
    return this.index.heightAt(position);
  }

  /** How far down the top of the row at `position` is, in px; the number of rows is the height of all of them. */
  offsetOf(position: number): number {
    return this.index.offsetOf(position);
  }

  /** The position of the row at `offset` px: the last row that shows for an offset past the end, the first for one before it. */
  rowAt(offset: number): number {
    return this.index.rowAt(offset);
  }

  /** How many characters of the line its row draws now: all of them, or the first of them while the line is cut. */
  drawn(entry: LineEntry): number {
    return this.isCut(entry, this.textRows(entry)) && !this.isOpen(entry)
      ? Math.min(entry.text.length, this.cutAt(this.wide[entry.n & this.mask] === 1))
      : entry.text.length;
  }

  /**
   * The row of text of the line, from 0, that holds the character at `offset`. For a line of one-cell characters it is the offset over the columns; the rows of a line the DOM measured are not a function of the columns, so its characters are taken to be
   * as wide as each other (the offset is in proportion to the characters drawn). It is never past the last row the line draws now, and 0 while no width is known.
   */
  rowOf(entry: LineEntry, offset: number): number {
    if (this.columnCount === 0) {
      return 0;
    }

    const rows = this.textRows(entry);
    const cut = this.isCut(entry, rows) && !this.isOpen(entry);
    const shown = cut ? Math.min(rows, this.rowCap) : rows;
    const said = (this.measured[entry.n & this.mask] ?? 0) > 0;
    const row = said
      ? Math.floor((offset * rows) / Math.max(1, this.drawn(entry)))
      : Math.floor(offset / this.columnCount);
    return Math.max(0, Math.min(row, shown - 1));
  }

  // ---- the arithmetic ----

  /**
   * Counts what a line that shows is at each cap, for `fittingCap`. A line that is cut at a cap shows `min(rows, cap)` rows and a control (a line of text more), or all its rows and a control when it is expanded; one that is not cut shows its rows.
   * It is cut at every cap under `stops`: under its rows, and at every cap when it holds more characters than 50 rows of its kind draw.
   */
  private count(entry: LineEntry): void {
    this.shownRows += 1;
    const rows = this.textRows(entry);
    const columns = this.columnCount;
    if (columns === 0 || (rows === 1 && entry.text.length <= columns)) {
      // One row, whatever the cap.
      return;
    }

    const stops =
      entry.text.length > this.cutAt(this.wide[entry.n & this.mask] === 1)
        ? WRAP_MAX_ROWS + 1
        : Math.min(rows, WRAP_MAX_ROWS + 1);
    if (this.isOpen(entry)) {
      this.countCaps(1, stops - 1, rows, 0);
    } else {
      this.countCaps(1, Math.min(rows, stops - 1), 0, 1);
      this.countCaps(rows + 1, stops - 1, rows, 0);
    }

    this.countCaps(stops, WRAP_MAX_ROWS, rows - 1, 0);
  }

  /** Adds `constant + slope x cap` lines of text to what the rows are at each cap from `from` to `to`. */
  private countCaps(from: number, to: number, constant: number, slope: number): void {
    if (from > to) {
      return;
    }

    this.capConstant[from] = (this.capConstant[from] ?? 0) + constant;
    this.capConstant[to + 1] = (this.capConstant[to + 1] ?? 0) - constant;
    this.capSlope[from] = (this.capSlope[from] ?? 0) + slope;
    this.capSlope[to + 1] = (this.capSlope[to + 1] ?? 0) - slope;
  }

  /** The largest cap from 1 to 50 under which the rows the last build counted fit the bound, and 1 when none does: the heights at each cap are summed from the differences, in 50 steps and no pass over the buffer. */
  private fittingCap(): number {
    let constant = 0;
    let slope = 0;
    let fits = 1;
    const rows = this.shownRows * this.metrics.rowHeight;
    for (let cap = 1; cap <= WRAP_MAX_ROWS; cap += 1) {
      constant += this.capConstant[cap] ?? 0;
      slope += this.capSlope[cap] ?? 0;
      if (
        rows + (constant + slope * cap) * this.metrics.lineHeight <=
        this.maxHeight + HEIGHT_EPSILON
      ) {
        fits = cap;
      }
    }

    return fits;
  }

  /** The rows the text of a line takes: what the DOM said of it, else its characters over the columns. */
  private textRows(entry: LineEntry): number {
    const said = this.measured[entry.n & this.mask] ?? 0;
    return said > 0 ? said : visualRows(entry.text.length, this.columnCount);
  }

  /** The characters of a line that is cut which are drawn: 50 rows of the columns, twice that for a line that may have characters narrower than a cell, so that the drawn text always fills 50 rows. They do not depend on the cap, so what the DOM said of them is true at every cap. */
  private cutAt(wide: boolean): number {
    return WRAP_MAX_ROWS * this.columnCount * (wide ? 2 : 1);
  }

  /** Whether the line is cut while it is not expanded: it takes more rows than the cap, or it is longer than what is drawn of it. No column, no cut. */
  private isCut(entry: LineEntry, rows: number): boolean {
    return (
      this.columnCount > 0 &&
      (rows > this.rowCap || entry.text.length > this.cutAt(this.wide[entry.n & this.mask] === 1))
    );
  }

  private isOpen(entry: LineEntry): boolean {
    return this.expanded.size > 0 && this.expanded.has(entry.n);
  }

  /** The height of a line, with no allocation: it is asked for every line that is appended. */
  private heightOfLine(entry: LineEntry): number {
    const rows = this.textRows(entry);
    const cut = this.isCut(entry, rows);
    return wrappedHeight(
      cut && !this.isOpen(entry) ? Math.min(rows, this.rowCap) : rows,
      cut,
      this.metrics,
    );
  }

  /** Gives the row at `position` the height its line has now; true when it changed. A row the filter hides is left as it is. */
  private heighten(position: number, entry: LineEntry): boolean {
    const before = this.index.heightAt(position);
    if (before === 0) {
      return false;
    }

    const after = this.heightOfLine(entry);
    if (after === before) {
      return false;
    }

    this.index.set(position, after);
    return true;
  }
}
