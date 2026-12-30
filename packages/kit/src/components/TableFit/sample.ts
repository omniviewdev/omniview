// The measurement behind the planner (ruling R9): a column's natural width is read from a SAMPLE of its rows, never from all of them.
// The mock measures every cell of every row in a max-content probe; that cannot be computed at scale (104 to 291 ms for 60,000 strings in
// WebKit, against 8 ms for the whole plan). The sample is the first 100 rows, the last 100, the rows in view and, for each column, the
// rows that hold its longest strings (a pass over the text lengths, not a measurement: `longestIndexes`); the table measures it once per
// change of data or columns and only lets a width grow while the user scrolls (`mergeSamples`). Without the longest strings a rare long
// value (a path, an image reference, a selector) that sits in neither end of the table is missed: the long-tailed set of the table bench
// was fitted 27 to 37 px short on three of seven text columns. The table bench records how close the sample is to a full measure, on real
// rows and on that set.

/** Rows measured from the start of the table. */
export const SAMPLE_HEAD = 100;
/** Rows measured from the end of the table. */
export const SAMPLE_TAIL = 100;
/** For each run of text of a column (and for its kept ends), the rows that hold the longest distinct strings that are measured. */
export const SAMPLE_LONGEST = 16;

/** The sizes a cell draws: its text, and its small second line. A list has one face (`data-ov-area="list"`), so none is for code. */
export type FitFont = 'text' | 'small';

/** The width of a string in a face, in px. */
export type TextMeasurer = (text: string, font: FitFont) => number;

/** One run of text in a cell. A cell with two lines (a name over its group) has two runs. */
export type TextRun = {
  readonly text: string;
  readonly font?: FitFont | undefined;
  /** What the cell draws beside the text, in px (the edge, the padding and the glyph of a chip): no measure of the text sees it. */
  readonly extra?: number | undefined;
};

/** The size of a run. Anything a plugin sends that is not one, as the `mono` of plugins built before 0.39, is the text of the list. */
const fontOf = (run: TextRun): FitFont => (run.font === 'small' ? 'small' : 'text');

/** A column to measure: how to read its text from a row, and how many trailing characters stay whole when it is cut. */
export type SampledColumn<TRow> = {
  readonly id: string;
  readonly text: (row: TRow) => string | readonly TextRun[];
  /** The number of trailing characters of the cell's first run that stay whole when the text is cut in the middle. */
  readonly tail?: ((row: TRow) => number) | undefined;
};

/** What the sample says about one column, in px. */
export type ColumnSample = {
  /** The widest run of any line in the sample. */
  readonly textWidth: number;
  /** The widest kept end in the sample: the part that tells siblings apart. */
  readonly tailWidth: number;
};

/** The row indexes to measure, each once, in ascending order: the head, the tail and the window of rows in view. */
export function sampleIndexes(
  count: number,
  visible?: { readonly first: number; readonly last: number },
): number[] {
  if (count <= 0) {
    return [];
  }

  if (count <= SAMPLE_HEAD + SAMPLE_TAIL) {
    return Array.from({ length: count }, (_, index) => index);
  }

  const wanted = new Set<number>();
  for (let index = 0; index < Math.min(count, SAMPLE_HEAD); index += 1) {
    wanted.add(index);
  }

  for (let index = Math.max(0, count - SAMPLE_TAIL); index < count; index += 1) {
    wanted.add(index);
  }

  if (visible !== undefined) {
    for (
      let index = Math.max(0, visible.first);
      index <= Math.min(count - 1, visible.last);
      index += 1
    ) {
      wanted.add(index);
    }
  }

  return [...wanted].sort((a, b) => a - b);
}

/** A short list of the heaviest distinct texts seen so far, heaviest first, a tie going to the row that came first. */
type Ranking = { readonly weights: number[]; readonly indexes: number[]; readonly texts: string[] };

const ranking = (): Ranking => ({ weights: [], indexes: [], texts: [] });

/** Whether a text of this weight can still enter the list: it is not full yet, or the text outweighs the lightest of the list. */
function admits(list: Ranking, count: number, weight: number): boolean {
  const lightest = list.weights.at(-1);
  return lightest === undefined || list.weights.length < count || weight > lightest;
}

/** Put a text in the list, heaviest first, behind the texts of equal weight; a text that is in the list already does not take a second place. */
function enter(list: Ranking, count: number, weight: number, index: number, text: string): void {
  if (list.texts.includes(text)) {
    return;
  }

  const heavier = list.weights.findIndex((other) => weight > other);
  const at = heavier < 0 ? list.weights.length : heavier;
  list.weights.splice(at, 0, weight);
  list.indexes.splice(at, 0, index);
  list.texts.splice(at, 0, text);
  if (list.weights.length > count) {
    list.weights.pop();
    list.indexes.pop();
    list.texts.pop();
  }
}

/**
 * For each column, the rows that hold its longest strings: the `count` longest distinct values of each run of its cell (a name and the
 * line under it are ranked apart, as they are drawn in two faces) and the `count` longest kept ends, longest first. It reads the text
 * of every row once and measures nothing, so it costs a pass over the rows, not over the canvas: a rare long value is found wherever it
 * sits, and what is then measured is a bounded number of strings however many rows there are. A value that occurs in many rows takes one
 * place, so it does not push out the next longest.
 *
 * Every row is read, because nothing but its text says whether it can enter a list: a column cannot tell the pass how long a value is
 * without building it, and a hint that under-counted would hide the longest value of the column. What the pass saves is everything around
 * the read: no closure or iterator per row, and the text of a value that cannot enter is never cut or compared.
 */
export function longestIndexes<TRow>(
  rows: readonly TRow[],
  columns: ReadonlyArray<SampledColumn<TRow>>,
  count: number = SAMPLE_LONGEST,
): Map<string, number[]> {
  const result = new Map<string, number[]>();
  for (const column of columns) {
    const lists = new Map<string, Ranking>();
    const listOf = (key: string): Ranking => {
      let list = lists.get(key);
      if (list === undefined) {
        list = ranking();
        lists.set(key, list);
      }

      return list;
    };

    const read = column.text;
    const tail = column.tail;
    // The lists of the cell as a string and of its first run, and of the kept ends, are met on nearly every row: found once.
    let plain: Ranking | undefined;
    let kept: Ranking | undefined;
    let index = -1;
    for (const row of rows) {
      index += 1;
      const content = read(row);
      let first: string;
      if (typeof content === 'string') {
        first = content;
        if (content !== '') {
          plain ??= listOf('0|text');
          if (admits(plain, count, content.length)) {
            enter(plain, count, content.length, index, content);
          }
        }
      } else {
        first = content[0]?.text ?? '';
        let position = -1;
        for (const run of content) {
          position += 1;
          if (run.text !== '') {
            const list = listOf(`${position}|${fontOf(run)}`);
            if (admits(list, count, run.text.length)) {
              enter(list, count, run.text.length, index, run.text);
            }
          }
        }
      }

      const keep = tail === undefined ? 0 : tail(row);
      if (keep > 0) {
        kept ??= listOf('kept');
        if (admits(kept, count, keep)) {
          enter(kept, count, keep, index, first.slice(-keep));
        }
      }
    }

    const indexes = new Set<number>();
    for (const list of lists.values()) {
      for (const index of list.indexes) {
        indexes.add(index);
      }
    }

    result.set(column.id, [...indexes]);
  }

  return result;
}

/**
 * What the sample knows about one face's glyphs, for the bound that decides which strings the canvas need not measure. A glyph's advance is
 * what the measurer says of the character alone (a width rounded up, so never less than the glyph's own); `widest` is the largest advance
 * met in the face.
 */
type Glyphs = { readonly advance: Map<string, number>; widest: number; unbounded: boolean };

const glyphsOf = new WeakMap<TextMeasurer, Record<FitFont, Glyphs>>();

function glyphsFor(measure: TextMeasurer): Record<FitFont, Glyphs> {
  let glyphs = glyphsOf.get(measure);
  if (glyphs === undefined) {
    const face = (): Glyphs => ({ advance: new Map(), widest: 0, unbounded: false });
    glyphs = { text: face(), small: face() };
    glyphsOf.set(measure, glyphs);
  }

  return glyphs;
}

/** The highest character that has an advance to bound with: beyond Latin Extended-B, shaping (joined, stacked, combined, wide) is not a sum of advances. */
const BOUNDED_BELOW = 0x300;
/** The fewest strings that are ranked by their bound: for fewer, the glyphs cost more calls than the strings. */
const PRUNE_FROM = 8;

/** The sum of the advances of the characters of a text, or infinity for a text this bound does not cover. Reads each advance once per face. */
function advances(text: string, glyphs: Glyphs, measure: TextMeasurer, font: FitFont): number {
  let sum = 0;
  for (let at = 0; at < text.length; at += 1) {
    if (text.charCodeAt(at) >= BOUNDED_BELOW) {
      return Number.POSITIVE_INFINITY;
    }

    const character = text.charAt(at);
    let advance = glyphs.advance.get(character);
    if (advance === undefined) {
      advance = measure(character, font);
      glyphs.advance.set(character, advance);
      if (advance > glyphs.widest) {
        glyphs.widest = advance;
      }
    }

    sum += advance;
  }

  return sum;
}

type Candidate = {
  readonly text: string;
  readonly font: FitFont;
  readonly extra: number;
  advances: number;
};

/**
 * The widest of some strings, measured as few times as the strings allow. The canvas measures a run no wider than its glyphs side by side
 * (kerning only closes a pair up) plus, at worst, one more widest glyph for whatever shaping adds (ligatures and contextual forms of a face
 * that has them), and one pixel for the rounding up. That is a bound for each string. The strings are taken widest bound first, and once the
 * widest measured is at least the next bound no other string can be wider, so the rest are never measured. The bound is read in the face the
 * measurer is made for, from the widths it gives single characters (the widest glyph is the widest it was asked about, so the bound is
 * never a constant of any face). A face whose measure beats its own bound by more than that is not trusted again: all its strings are
 * measured from then on.
 */
function widestOf(
  strings: Iterable<Candidate>,
  measure: TextMeasurer,
  width: (text: string, font: FitFont) => number,
): number {
  const glyphs = glyphsFor(measure);
  const list = [...strings];
  if (list.length < PRUNE_FROM) {
    let best = 0;
    for (const entry of list) {
      best = Math.max(best, width(entry.text, entry.font) + entry.extra);
    }

    return best;
  }

  for (const entry of list) {
    const face = glyphs[entry.font];
    entry.advances = face.unbounded
      ? Number.POSITIVE_INFINITY
      : advances(entry.text, face, measure, entry.font);
  }

  const upper = (entry: Candidate) => entry.advances + glyphs[entry.font].widest + 1 + entry.extra;
  list.sort((a, b) => {
    const x = upper(a);
    const y = upper(b);
    return x === y ? 0 : x < y ? 1 : -1;
  });

  let best = 0;
  for (const entry of list) {
    if (upper(entry) <= best) {
      break;
    }

    const measured = width(entry.text, entry.font);
    best = Math.max(best, measured + entry.extra);
    if (measured > entry.advances + glyphs[entry.font].widest + 1) {
      // The bound was beaten: whatever it skipped in this face is no longer known to be narrower.
      glyphs[entry.font].unbounded = true;
      for (const other of list) {
        best = Math.max(best, width(other.text, other.font) + other.extra);
      }

      break;
    }
  }

  return best;
}

/**
 * The widest text and kept end of each column over the rows at `indexes`, and over the rows `longest` names for that column. A string is
 * measured once however often it occurs, and a string that cannot be wider than one already measured is not measured at all.
 */
export function measureSample<TRow>(
  rows: readonly TRow[],
  indexes: readonly number[],
  columns: ReadonlyArray<SampledColumn<TRow>>,
  measure: TextMeasurer,
  longest?: ReadonlyMap<string, readonly number[]>,
): Map<string, ColumnSample> {
  const seen = new Map<string, number>();
  const width = (text: string, font: FitFont) => {
    const key = `${font}|${text}`;
    let measured = seen.get(key);
    if (measured === undefined) {
      measured = measure(text, font);
      seen.set(key, measured);
    }

    return measured;
  };

  const result = new Map<string, ColumnSample>();
  for (const column of columns) {
    const texts = new Map<string, Candidate>();
    const ends = new Map<string, Candidate>();
    const read = (index: number) => {
      const row = rows[index];
      if (row === undefined) {
        return;
      }

      const content = column.text(row);
      const runs: readonly TextRun[] = typeof content === 'string' ? [{ text: content }] : content;
      let position = -1;
      for (const run of runs) {
        position += 1;
        if (run.text === '') {
          continue;
        }

        const font = fontOf(run);
        const extra = run.extra ?? 0;
        const key = `${font}|${extra}|${run.text}`;
        if (!texts.has(key)) {
          texts.set(key, { text: run.text, font, extra, advances: 0 });
        }

        const kept = position === 0 ? (column.tail?.(row) ?? 0) : 0;
        if (kept > 0) {
          const end = run.text.slice(-kept);
          const endKey = `${font}|${end}`;
          if (!ends.has(endKey)) {
            ends.set(endKey, { text: end, font, extra: 0, advances: 0 });
          }
        }
      }
    };

    for (const index of indexes) {
      read(index);
    }

    for (const index of longest?.get(column.id) ?? []) {
      read(index);
    }

    result.set(column.id, {
      textWidth: widestOf(texts.values(), measure, width),
      tailWidth: widestOf(ends.values(), measure, width),
    });
  }

  return result;
}

/** A width that was measured is only ever replaced by a larger one: a column does not shrink and grow while the user scrolls. */
export function mergeSamples(
  previous: ReadonlyMap<string, ColumnSample> | undefined,
  next: ReadonlyMap<string, ColumnSample>,
): Map<string, ColumnSample> {
  const merged = new Map<string, ColumnSample>();
  for (const [id, sample] of next) {
    const before = previous?.get(id);
    merged.set(
      id,
      before === undefined
        ? sample
        : {
            textWidth: Math.max(before.textWidth, sample.textWidth),
            tailWidth: Math.max(before.tailWidth, sample.tailWidth),
          },
    );
  }

  return merged;
}

/** The part of a canvas 2D context the measurer uses. */
export type MeasuringContext = {
  font: string;
  measureText: (text: string) => { readonly width: number };
};

/**
 * A measurer over a canvas context, with the CSS font of each face. Widths are rounded up to whole pixels (a column never gets one pixel
 * too few), and a width is remembered per face and string. A canvas has no `font-variant-numeric`, and figures in a column are drawn at
 * one width, that of the zero: every digit is measured as one.
 */
export function createTextMeasurer(
  fonts: Readonly<Record<FitFont, string>>,
  context: MeasuringContext,
): TextMeasurer {
  const remembered: Record<FitFont, Map<string, number>> = { text: new Map(), small: new Map() };
  return (text, font) => {
    const cache = remembered[font];
    let width = cache.get(text);
    if (width === undefined) {
      if (context.font !== fonts[font]) {
        context.font = fonts[font];
      }

      width = Math.ceil(context.measureText(text.replaceAll(/\d/gu, '0')).width);
      // A cache that is allowed to grow without bound is a leak; names repeat, so a few thousand entries is a long memory.
      if (cache.size >= 4096) {
        cache.clear();
      }

      cache.set(text, width);
    }

    return width;
  };
}

/**
 * Set the engine's text machinery up before the first sample: its first `measureText` loads and shapes a face, which costs 3 to 4.5 ms
 * in Chromium and WebKit (B5), more than the whole sample of a warm page. One short string in each face, on a context nobody keeps.
 */
export function warmTextMeasurer(
  fonts: Readonly<Record<FitFont, string>>,
  context: MeasuringContext,
): void {
  for (const font of ['text', 'small'] as const) {
    context.font = fonts[font];
    context.measureText('Hg');
  }
}
