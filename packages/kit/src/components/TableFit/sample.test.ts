// The measurement behind the planner (ruling R9): never all the content. Measuring every string costs 104 to 291 ms for 60,000 strings in
// WebKit against a budget of 8 ms for the whole plan (plan 3.3 item 5; RT1 4.6), so a column's natural width is read from a sample: the
// first 100 rows, the last 100, the rows in view and the rows that hold the longest strings of each column, once per change of data or
// columns. The longest strings are there because a rare long value (a path, an image reference, a selector) sits in neither end of the
// table: without them the long-tailed set of the table bench was fitted 27 to 37 px short on three of seven text columns (B5).
import { describe, expect, it } from 'vitest';
import corpusFile from './sample.corpus.json';
import {
  createTextMeasurer,
  longestIndexes,
  measureSample,
  sampleIndexes,
  SAMPLE_HEAD,
  SAMPLE_LONGEST,
  SAMPLE_TAIL,
  warmTextMeasurer,
  type ColumnSample,
  type FitFont,
  type MeasuringContext,
  type SampledColumn,
  type TextMeasurer,
  type TextRun,
} from './sample';

describe('which rows are measured', () => {
  it('is nothing for no rows', () => {
    expect(sampleIndexes(0)).toEqual([]);
  });

  it('is every row when the table is small', () => {
    expect(sampleIndexes(150)).toEqual(Array.from({ length: 150 }, (_, index) => index));
  });

  it('is the first 100 and the last 100 for a large table, each once, in order', () => {
    const indexes = sampleIndexes(5000);
    expect(indexes).toHaveLength(SAMPLE_HEAD + SAMPLE_TAIL);
    expect(indexes.slice(0, 3)).toEqual([0, 1, 2]);
    expect(indexes.at(-1)).toBe(4999);
    expect(indexes).toEqual([...indexes].sort((a, b) => a - b));
    expect(new Set(indexes).size).toBe(indexes.length);
  });

  it('adds the rows in view', () => {
    const indexes = sampleIndexes(5000, { first: 2000, last: 2030 });
    expect(indexes).toHaveLength(SAMPLE_HEAD + SAMPLE_TAIL + 31);
    expect(indexes).toContain(2000);
    expect(indexes).toContain(2030);
  });

  it('clamps a window that reaches outside the rows and does not repeat a row it shares with the head', () => {
    const indexes = sampleIndexes(5000, { first: -5, last: 120 });
    expect(Math.min(...indexes)).toBe(0);
    expect(new Set(indexes).size).toBe(indexes.length);
    expect(indexes).toHaveLength(SAMPLE_TAIL + 121);
    expect(sampleIndexes(40, { first: 30, last: 90 })).toHaveLength(40);
  });
});

// A fake face: 7 px a character at 13 px, 6 px at 12 px.
const fakeWidths: Record<string, number> = { text: 7, small: 6 };
function counting() {
  const calls: Array<{ text: string; font: string }> = [];
  const measure: TextMeasurer = (text, font) => {
    calls.push({ text, font });
    return text.length * (fakeWidths[font] ?? 7);
  };

  return { measure, calls };
}

type Row = { name: string; group: string };
const columns: Array<SampledColumn<Row>> = [
  {
    id: 'name',
    text: (row) => [{ text: row.name }, { text: row.group, font: 'small' }],
    tail: () => 6,
  },
  { id: 'group', text: (row) => row.group },
];

describe('measuring a sample', () => {
  const rows: Row[] = Array.from({ length: 60_000 }, (_, index) => ({
    name: `workload-${index}-x7q2z`,
    group: `group-${index % 40}`,
  }));

  it('reads the widest text of each column, a run in its own face, and the widest kept end', () => {
    const { measure } = counting();
    const sample = measureSample(rows, sampleIndexes(rows.length), columns, measure);
    // The widest name in the sample is `workload-59999-x7q2z` (20 chars, 7 px each); the second line is 6 px a character.
    expect(sample.get('name')?.textWidth).toBe(Math.max(20 * 7, 'group-39'.length * 6));
    expect(sample.get('name')?.tailWidth).toBe(6 * 7);
    expect(sample.get('group')?.textWidth).toBe('group-39'.length * 7);
  });

  it('never measures all the content: a few hundred strings for 60,000 rows', () => {
    const { measure, calls } = counting();
    measureSample(
      rows,
      sampleIndexes(rows.length, { first: 30_000, last: 30_030 }),
      columns,
      measure,
    );
    // 231 rows; the name column holds two runs and a kept end, the group column one run; repeated strings are measured once.
    expect(calls.length).toBeLessThan(231 * 4);
    expect(calls.length).toBeLessThan(rows.length / 50);
  });

  it('measures the same string once', () => {
    const { measure, calls } = counting();
    const same: Row[] = Array.from({ length: 500 }, () => ({ name: 'api', group: 'core' }));
    measureSample(
      same,
      sampleIndexes(same.length),
      [{ id: 'name', text: (row) => row.name }],
      measure,
    );
    expect(calls).toHaveLength(1);
  });

  it('gives a column with no text nothing to measure', () => {
    const { measure, calls } = counting();
    const sample = measureSample(rows, [0, 1, 2], [{ id: 'age', text: () => '' }], measure);
    expect(calls).toHaveLength(0);
    expect(sample.get('age')).toEqual({ textWidth: 0, tailWidth: 0 });
  });
});

describe('the rows that hold the longest strings', () => {
  // Seven thousand short names, with a handful of long ones in the middle: the shape of a table whose values are mostly short and
  // sometimes a path.
  const long = new Map<number, string>([
    [3100, 'x'.repeat(90)],
    [3200, 'y'.repeat(80)],
    [4400, 'z'.repeat(70)],
  ]);
  const rows: Row[] = Array.from({ length: 7000 }, (_, index) => ({
    name: long.get(index) ?? `job-${index % 50}`,
    group: `g-${index % 7}`,
  }));
  const flat: Array<SampledColumn<Row>> = [{ id: 'name', text: (row) => row.name }];

  it('finds a rare long value that is in neither end of the table, which the head, the tail and the window miss', () => {
    const { measure } = counting();
    const missed = measureSample(
      rows,
      sampleIndexes(rows.length, { first: 10, last: 40 }),
      flat,
      measure,
    );
    expect(missed.get('name')?.textWidth).toBeLessThan(90 * 7);
    const found = measureSample(
      rows,
      sampleIndexes(rows.length, { first: 10, last: 40 }),
      flat,
      measure,
      longestIndexes(rows, flat),
    );
    expect(found.get('name')?.textWidth).toBe(90 * 7);
  });

  it('lists, for each column, the rows of its longest strings, longest first, and no more than the bound', () => {
    const found = longestIndexes(rows, flat);
    expect(found.get('name')?.slice(0, 3)).toEqual([3100, 3200, 4400]);
    expect(found.get('name')?.length).toBeLessThanOrEqual(SAMPLE_LONGEST);
    expect(SAMPLE_LONGEST).toBe(16);
    expect(longestIndexes(rows, flat, 2).get('name')).toEqual([3100, 3200]);
  });

  it('keeps distinct strings: a longest value that occurs in many rows takes one place, so the next longest is not pushed out', () => {
    const copies: Row[] = Array.from({ length: 1000 }, (_, index) => ({
      name: index % 2 === 0 ? 'p'.repeat(60) : index === 501 ? 'q'.repeat(59) : 'r',
      group: '',
    }));
    const found = longestIndexes(copies, flat, 4).get('name') ?? [];
    // 500 rows hold the longest string, one holds the second longest: both are in the list.
    expect(found).toContain(501);
    expect(found.filter((index) => index % 2 === 0)).toHaveLength(1);
  });

  it('ranks every run of a cell on its own, so a long second line is found though the first lines are short', () => {
    const stacked: Array<SampledColumn<Row>> = [
      { id: 'name', text: (row) => [{ text: row.name }, { text: row.group, font: 'small' }] },
    ];
    const two: Row[] = Array.from({ length: 3000 }, (_, index) => ({
      name: `n-${index % 10}`,
      group: index === 2222 ? 'g'.repeat(50) : `g-${index % 7}`,
    }));
    expect(longestIndexes(two, stacked, 3).get('name')).toContain(2222);
  });

  it('adds the rows whose kept end is the longest, for a column that cuts its names in the middle', () => {
    const kept: Array<SampledColumn<Row>> = [
      { id: 'name', text: (row) => row.name, tail: (row) => (row.name.length === 70 ? 12 : 6) },
    ];
    const found = longestIndexes(rows, kept, 2).get('name') ?? [];
    expect(found).toContain(4400);
  });

  it('has nothing for a column with no text, and nothing for no rows', () => {
    expect(longestIndexes(rows, [{ id: 'age', text: () => '' }]).get('age')).toEqual([]);
    expect(longestIndexes([], flat).get('name')).toEqual([]);
  });

  it('measures a bounded number of strings however many rows there are, and each distinct string once', () => {
    const { measure, calls } = counting();
    const unique: Row[] = Array.from({ length: 20_000 }, (_, index) => ({
      name: `name-${String(index).padStart(6, '0')}${'x'.repeat(index % 40)}`,
      group: '',
    }));
    measureSample(
      unique,
      sampleIndexes(unique.length, { first: 9000, last: 9030 }),
      flat,
      measure,
      longestIndexes(unique, flat),
    );
    expect(calls.length).toBeLessThanOrEqual(SAMPLE_HEAD + SAMPLE_TAIL + 31 + SAMPLE_LONGEST);
  });

  it('reads the text of each row once and calls no measurer, so the pass over the rows is cheap', () => {
    let reads = 0;
    const counted: Array<SampledColumn<Row>> = [
      {
        id: 'name',
        text: (row) => {
          reads += 1;
          return row.name;
        },
      },
    ];
    longestIndexes(rows, counted);
    expect(reads).toBe(rows.length);
  });
});

describe('the canvas measurer', () => {
  function fakeContext() {
    const fonts: string[] = [];
    const measured: string[] = [];
    let font = '';
    const context = {
      get font() {
        return font;
      },
      set font(value: string) {
        font = value;
        fonts.push(value);
      },
      measureText(text: string) {
        measured.push(`${font}|${text}`);
        return { width: text.length * 7.4 };
      },
    };
    return { context, fonts, measured };
  }

  it('measures with the face of each run and rounds up to whole pixels', () => {
    const { context } = fakeContext();
    const measure = createTextMeasurer({ text: '13px a', small: '12px a' }, context);
    expect(measure('abcde', 'text')).toBe(Math.ceil(5 * 7.4));
    expect(measure('abcde', 'small')).toBe(Math.ceil(5 * 7.4));
  });

  it('measures every digit as a zero: a canvas cannot be told of figures of one width', () => {
    const { context, measured } = fakeContext();
    createTextMeasurer({ text: '13px a', small: '12px a' }, context)('10.1.17.4', 'text');
    expect(measured).toEqual(['13px a|00.0.00.0']);
  });

  it('remembers what it measured', () => {
    const { context, measured } = fakeContext();
    const measure = createTextMeasurer({ text: '13px a', small: '12px a' }, context);
    measure('running', 'text');
    measure('running', 'text');
    measure('running', 'small');
    expect(measured).toEqual(['13px a|running', '12px a|running']);
  });
});

// ---- the sample that was measured in full, against the one that prunes (B5, docs/ui-next/baseline/columns/B5-PROFILE.md) ------------------
// `sample.corpus.json` is a subset of the table bench's corpus: the real rows (`real`) and the long-tailed set (`tail`), each with its
// head, its tail, every 40th row and the rows that hold the 16 longest values of each text column, so what the pass finds is in it.

type Item = {
  readonly name: string;
  readonly group: string;
  readonly nameTail: number;
  readonly createdAt?: number;
  readonly node?: string;
  readonly ip?: string;
};
const corpus = corpusFile as unknown as { real: Item[]; tail: Item[] };
const stem = (row: Item) => row.name.slice(0, row.name.length - row.nameTail);
const itemColumns: Array<SampledColumn<Item>> = [
  {
    id: 'name',
    text: (row) => [{ text: row.name }, { text: row.group, font: 'small' }],
    tail: (row) => row.nameTail,
  },
  { id: 'node', text: (row) => row.node ?? '' },
  { id: 'ip', text: (row) => row.ip ?? '' },
  { id: 'controller', text: stem },
  { id: 'group', text: (row) => row.group },
  {
    id: 'created',
    text: (row) =>
      row.createdAt === undefined
        ? ''
        : new Date(row.createdAt).toISOString().slice(0, 19).replace('T', ' '),
  },
  { id: 'selector', text: (row) => `app.example.io/name=${stem(row)}` },
];

/**
 * A face that is not a fake: each character has its own advance (narrow i l . - :, wide m w W M @, the rest between), a few pairs kern
 * tighter, and a run is wider than its glyphs by nothing. `faces` counts the faces' scale: the small face is 12/13 of the text face.
 */
const SCALE: Record<FitFont, number> = { text: 1, small: 12 / 13 };
function advanceOf(character: string): number {
  if ("il.-:/,;' |!".includes(character)) {
    return 3.4;
  }

  if ('mwWM@%'.includes(character)) {
    return 11.2;
  }

  return 6.1 + (character.charCodeAt(0) % 7) * 0.45;
}

function faceContext() {
  let scale = 1;
  const calls: string[] = [];
  const context: MeasuringContext = {
    get font() {
      return String(scale);
    },
    set font(value: string) {
      scale = Number(value);
    },
    measureText(text: string) {
      calls.push(text);
      let width = 0;
      for (let at = 0; at < text.length; at += 1) {
        width += advanceOf(text.charAt(at));
        if (at > 0 && (text.charCodeAt(at) + text.charCodeAt(at - 1)) % 11 === 0) {
          width -= 0.8;
        }
      }

      return { width: width * scale };
    },
  };
  return { context, calls };
}

const faces: Record<FitFont, string> = { text: String(SCALE.text), small: String(SCALE.small) };

/** `measureSample` as it was before pruning: every distinct string of the sample is measured, the widest is kept. */
function measureEverything<TRow>(
  rows: readonly TRow[],
  indexes: readonly number[],
  columns: ReadonlyArray<SampledColumn<TRow>>,
  measure: TextMeasurer,
  longest?: ReadonlyMap<string, readonly number[]>,
): Map<string, ColumnSample> {
  const result = new Map<string, ColumnSample>();
  for (const column of columns) {
    let textWidth = 0;
    let tailWidth = 0;
    const read = (index: number) => {
      const row = rows[index];
      if (row === undefined) {
        return;
      }

      const content = column.text(row);
      const runs: readonly TextRun[] = typeof content === 'string' ? [{ text: content }] : content;
      for (const [position, run] of runs.entries()) {
        if (run.text === '') {
          continue;
        }

        const font = run.font ?? 'text';
        textWidth = Math.max(textWidth, measure(run.text, font) + (run.extra ?? 0));
        const kept = position === 0 ? (column.tail?.(row) ?? 0) : 0;
        if (kept > 0) {
          tailWidth = Math.max(tailWidth, measure(run.text.slice(-kept), font));
        }
      }
    };

    for (const index of indexes) {
      read(index);
    }

    for (const index of longest?.get(column.id) ?? []) {
      read(index);
    }

    result.set(column.id, { textWidth, tailWidth });
  }

  return result;
}

/** `longestIndexes` as it was before its loop was rewritten. */
function longestIndexesBefore<TRow>(
  rows: readonly TRow[],
  columns: ReadonlyArray<SampledColumn<TRow>>,
  count: number = SAMPLE_LONGEST,
): Map<string, number[]> {
  type Ranking = Array<{ weight: number; index: number; text: string }>;
  const rank = (list: Ranking, weight: number, index: number, text: () => string) => {
    const lightest = list.at(-1);
    if (list.length >= count && lightest !== undefined && weight <= lightest.weight) {
      return;
    }

    const wanted = text();
    if (list.some((entry) => entry.text === wanted)) {
      return;
    }

    const at = list.findIndex((entry) => weight > entry.weight);
    list.splice(at < 0 ? list.length : at, 0, { weight, index, text: wanted });
    if (list.length > count) {
      list.pop();
    }
  };

  const result = new Map<string, number[]>();
  for (const column of columns) {
    const lists = new Map<string, Ranking>();
    const listOf = (key: string): Ranking => {
      let list = lists.get(key);
      if (list === undefined) {
        list = [];
        lists.set(key, list);
      }

      return list;
    };

    for (const [index, row] of rows.entries()) {
      const content = column.text(row);
      if (typeof content === 'string') {
        if (content !== '') {
          rank(listOf('0|text'), content.length, index, () => content);
        }
      } else {
        for (const [position, run] of content.entries()) {
          if (run.text !== '') {
            rank(
              listOf(`${position}|${run.font ?? 'text'}`),
              run.text.length,
              index,
              () => run.text,
            );
          }
        }
      }

      const kept = column.tail?.(row) ?? 0;
      if (kept > 0) {
        const first = typeof content === 'string' ? content : (content[0]?.text ?? '');
        rank(listOf('kept'), kept, index, () => first.slice(-kept));
      }
    }

    const indexes = new Set<number>();
    for (const list of lists.values()) {
      for (const entry of list) {
        indexes.add(entry.index);
      }
    }

    result.set(column.id, [...indexes]);
  }

  return result;
}

describe('the pass over the rows after its loop was rewritten', () => {
  it.each(['real', 'tail'] as const)(
    'finds the same rows, in the same order, as before on the %s corpus',
    (name) => {
      const rows = corpus[name];
      expect(longestIndexes(rows, itemColumns)).toEqual(longestIndexesBefore(rows, itemColumns));
      expect(longestIndexes(rows, itemColumns, 3)).toEqual(
        longestIndexesBefore(rows, itemColumns, 3),
      );
    },
  );

  it('keeps the rule for a column whose cell is a string in some rows and runs in others, and for equal weights', () => {
    const mixed: Array<SampledColumn<{ n: number }>> = [
      {
        id: 'mixed',
        text: ({ n }) =>
          n % 3 === 0
            ? 'a'.repeat(1 + (n % 9))
            : [{ text: 'b'.repeat(1 + (n % 7)) }, { text: 'c'.repeat(n % 5), font: 'small' }],
        tail: ({ n }) => n % 4,
      },
    ];
    const rows = Array.from({ length: 400 }, (_, n) => ({ n }));
    expect(longestIndexes(rows, mixed, 4)).toEqual(longestIndexesBefore(rows, mixed, 4));
  });
});

describe('measuring a sample by pruning what cannot be wider', () => {
  const cases = [
    ['real', corpus.real],
    ['tail', corpus.tail],
  ] as const;

  it.each(cases)(
    'is the sample that measures every string, on the %s corpus: the same widths for every column',
    (_name, rows) => {
      const indexes = sampleIndexes(rows.length, { first: 100, last: 140 });
      const longest = longestIndexes(rows, itemColumns);
      const everything = measureEverything(
        rows,
        indexes,
        itemColumns,
        createTextMeasurer(faces, faceContext().context),
        longest,
      );
      const pruned = measureSample(
        rows,
        indexes,
        itemColumns,
        createTextMeasurer(faces, faceContext().context),
        longest,
      );
      expect([...pruned]).toEqual([...everything]);
    },
  );

  it.each(cases)(
    'is the same sample when the sample is the head and the tail alone, on the %s corpus',
    (_name, rows) => {
      const indexes = sampleIndexes(rows.length);
      const everything = measureEverything(
        rows,
        indexes,
        itemColumns,
        createTextMeasurer(faces, faceContext().context),
      );
      const pruned = measureSample(
        rows,
        indexes,
        itemColumns,
        createTextMeasurer(faces, faceContext().context),
      );
      expect([...pruned]).toEqual([...everything]);
    },
  );

  it.each(cases)(
    'asks the canvas for fewer strings than the sample holds, on the %s corpus',
    (_name, rows) => {
      const indexes = sampleIndexes(rows.length, { first: 100, last: 140 });
      const longest = longestIndexes(rows, itemColumns);
      const full = faceContext();
      measureEverything(
        rows,
        indexes,
        itemColumns,
        createTextMeasurer(faces, full.context),
        longest,
      );
      const some = faceContext();
      measureSample(rows, indexes, itemColumns, createTextMeasurer(faces, some.context), longest);
      // What is asked includes the advance of every character the bound reads, so the saving is net of them.
      expect(some.calls.length).toBeLessThan(full.calls.length * 0.75);
    },
  );

  it('reads the advance of a character once per measurer however many tables and columns use it', () => {
    const rows = corpus.real;
    const { context, calls } = faceContext();
    const measure = createTextMeasurer(faces, context);
    const indexes = sampleIndexes(rows.length);
    measureSample(rows, indexes, itemColumns, measure);
    const first = calls.length;
    measureSample(rows, indexes, itemColumns, measure);
    // The strings and characters are remembered by the measurer: the second sample asks for nothing it did not ask before.
    expect(calls.length).toBe(first);
  });

  it('measures a string whose characters have no bound (beyond U+02FF) however narrow the others are', () => {
    const wide: Array<{ text: string }> = [
      { text: 'a'.repeat(30) },
      { text: '日本語'.repeat(2) },
      { text: 'b'.repeat(29) },
    ];
    const { context } = faceContext();
    // Every glyph of the CJK string is 40 px here; the Latin ones are 6 to 9.
    const measure = createTextMeasurer(faces, {
      ...context,
      measureText: (text: string) => ({
        width: [...text].reduce(
          (sum, character) => sum + (character.charCodeAt(0) > 0x2ff ? 40 : 6.5),
          0,
        ),
      }),
    });
    const sample = measureSample(
      wide,
      [0, 1, 2],
      [{ id: 'text', text: (row) => row.text }],
      measure,
    );
    expect(sample.get('text')?.textWidth).toBe(240);
  });

  it('adds what a run draws beside its text to the bound, so a short text with a wide chip is not skipped', () => {
    const chips: Array<{ text: string; extra: number }> = [
      { text: 'a'.repeat(30), extra: 0 },
      { text: 'a'.repeat(5), extra: 400 },
      { text: 'a'.repeat(29), extra: 0 },
      { text: 'a'.repeat(28), extra: 0 },
      { text: 'a'.repeat(27), extra: 0 },
      { text: 'a'.repeat(26), extra: 0 },
      { text: 'a'.repeat(25), extra: 0 },
      { text: 'a'.repeat(24), extra: 0 },
      { text: 'a'.repeat(23), extra: 0 },
    ];
    const { context } = faceContext();
    const measure = createTextMeasurer(faces, context);
    const column: SampledColumn<{ text: string; extra: number }> = {
      id: 'chip',
      text: (row) => [{ text: row.text, extra: row.extra }],
    };
    const indexes = chips.map((_, index) => index);
    expect(measureSample(chips, indexes, [column], measure)).toEqual(
      measureEverything(chips, indexes, [column], createTextMeasurer(faces, faceContext().context)),
    );
  });
});

describe('warming the canvas', () => {
  it('measures one short string in each face, so the engine has set its fonts up before the first sample', () => {
    const fonts: string[] = [];
    const measured: string[] = [];
    let font = '';
    const context: MeasuringContext = {
      get font() {
        return font;
      },
      set font(value: string) {
        font = value;
        fonts.push(value);
      },
      measureText(text: string) {
        measured.push(`${font}|${text}`);
        return { width: 0 };
      },
    };
    warmTextMeasurer({ text: '13px a', small: '12px a' }, context);
    expect(measured.map((entry) => entry.split('|')[0])).toEqual(['13px a', '12px a']);
  });
});
