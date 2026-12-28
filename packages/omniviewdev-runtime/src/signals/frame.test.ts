import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { decodeFrame, SignalFrameError, type SignalFrame } from './frame';

// The goldens are written by Go from the SDK's builders (`backend/pkg/signals/desktop/frames_golden_test.go`): each frame as the SDK's encoder writes it, and beside it what Go holds of each row.
const folder = new URL('../../../../backend/pkg/signals/desktop/testdata/frames/', import.meta.url);
const names = [
  'events',
  'logs-stream',
  'no-data',
  'numeric',
  'series-empty',
  'series-grid',
  'series-irregular',
  'truncated',
] as const;
const wire = (name: string): string => readFileSync(new URL(`${name}.json`, folder), 'utf8');
const decoded = (name: string): SignalFrame => decodeFrame(JSON.parse(wire(name)));

interface Held {
  readonly rows: number;
  readonly kind: string;
  readonly fields: ReadonlyArray<{
    readonly name: string;
    readonly display: string;
    readonly type: string;
    readonly unit: string;
    readonly labels: ReadonlyArray<readonly [string, string]>;
    readonly values: readonly unknown[];
  }>;
}

/** Every value of every row of a field. */
const valuesOf = (frame: SignalFrame, at: number): unknown[] =>
  Array.from({ length: frame.rows }, (_, row) => frame.fields[at]?.value(row));

describe('the goldens that Go writes', () => {
  it.each(names)('%s decodes to the values that Go holds', (name) => {
    const held = JSON.parse(readFileSync(new URL(`${name}.values.json`, folder), 'utf8')) as Held;
    const frame = decoded(name);

    expect(frame.kind).toBe(held.kind);
    expect(frame.version).toEqual([1, 0]);
    expect(frame.rows).toBe(held.rows);
    expect(
      frame.fields.map((field, at) => ({
        name: field.name,
        display: field.display ?? '',
        type: field.type,
        unit: field.unit ?? '',
        labels: field.labels,
        values: valuesOf(frame, at),
      })),
    ).toEqual(held.fields);
  });

  it('reads the times of a grid from the grid and of an irregular series from the sum of its steps', () => {
    const grid = decoded('series-grid').field('time');
    expect([grid?.value(0), grid?.value(1), grid?.value(5)]).toEqual([
      1_795_000_000_000_000, 1_795_000_015_000_000, 1_795_000_075_000_000,
    ]);
    const summed = decoded('series-irregular').field('time');
    expect([summed?.value(1), summed?.value(4)]).toEqual([
      1_795_000_015_000_000, 1_795_000_060_822_000,
    ]);
  });

  it('reads a log line that has no time as no time, never 0', () => {
    expect(decoded('logs-stream').field('time')?.value(1)).toBeNull();
    // A time of another kind of frame is a time whatever it says.
    expect(
      decodeFrame(series({ f: [{ n: 'time', t: 'time', g: [0, 1] }, value()] }))
        .field('time')
        ?.value(0),
    ).toBe(0);
  });

  it('says which field holds the value of a series and of a numeric frame', () => {
    expect([decoded('series-grid').valueField?.name, decoded('numeric').valueField?.name]).toEqual([
      'cpu_usage',
      'cpu_usage',
    ]);
    expect([
      decoded('logs-stream').valueField,
      decoded('events').valueField,
      decoded('no-data').valueField,
    ]).toEqual([undefined, undefined, undefined]);
  });

  it('reads a null number as no value, never 0', () => {
    const value = decoded('series-grid').field('cpu_usage');
    expect([value?.value(0), value?.value(3), value?.value(1)]).toEqual([null, null, 0.125]);
  });

  it('reads a row outside the frame as no value', () => {
    const frame = decoded('series-grid');
    expect([
      frame.field('time')?.value(6),
      frame.field('time')?.value(-1),
      frame.field('cpu_usage')?.value(6),
    ]).toEqual([null, null, null]);
  });

  it('keeps the meta: the status, the tables by their numbers, the window, what was cut and the sequence', () => {
    expect(decoded('no-data').meta).toMatchObject({
      status: 'denied',
      message: 'access to the source was denied',
    });
    expect(decoded('no-data').fields).toEqual([]);
    expect(decoded('truncated').meta.truncated).toEqual({
      truncated: true,
      causes: expect.arrayContaining(['rows', 'clockSkew']),
    });
    const logs = decoded('logs-stream').meta;
    expect(logs.seq).toBe(42);
    expect([...logs.subjects.keys()]).toEqual([7]);
    expect(logs.sources.get(11)).toMatchObject({
      id: '__proto__',
      subject: 7,
      labels: [['toString', '__proto__']],
      timesAreSource: true,
    });
    expect(logs.subjects.get(7)).toMatchObject({
      pluginId: 'alpha',
      route: { connection: 'a' },
      reference: { address: { id: 'one' } },
    });
    expect(decoded('series-irregular').meta.window).toEqual({
      from: 1_795_000_000_000_000,
      to: 1_795_000_076_370_000,
    });
  });
});

describe('words of a plugin are data', () => {
  it('a label, a field name and a source id named __proto__ stay what they are', () => {
    const frame = decodeFrame(
      JSON.parse(
        '{"k":"series","v":[1,0],"r":1,"f":[{"n":"time","t":"time","g":[1,1]},{"n":"__proto__","t":"number","l":[["__proto__","constructor"]],"v":[2]}],"m":{"status":"ok","sources":[{"n":0,"id":"__proto__","subject":0,"labels":[["__proto__","x"]],"timesAreSource":false}]}}',
      ),
    );

    expect(frame.field('__proto__')?.value(0)).toBe(2);
    expect(frame.field('__proto__')?.labels).toEqual([['__proto__', 'constructor']]);
    expect(frame.field('constructor')).toBeUndefined();
    expect(frame.meta.sources.get(0)?.id).toBe('__proto__');
  });
});

const time = (over: Record<string, unknown> = { g: [1, 1] }) => ({ n: 'time', t: 'time', ...over });
const value = (over: Record<string, unknown> = {}) => ({ n: 'x', t: 'number', v: [1], ...over });
/** A series of one point, with what a test says of it. */
const series = (over: Record<string, unknown> = {}): unknown => ({
  k: 'series',
  v: [1, 0],
  r: 1,
  f: [time(), value()],
  m: { status: 'ok' },
  ...over,
});
const full = (rows: number) => Array.from({ length: rows }, () => 1);

describe('a frame that is not the shape of its kind is refused', () => {
  it.each([
    [
      'more points than a series holds',
      series({ r: 10_001, f: [time(), value({ v: full(10_001) })] }),
    ],
    [
      'a count of rows that would not fit in memory',
      series({ r: 1e12, f: [time({ d: [1] }), value()] }),
    ],
    ['more rows than a numeric frame holds', numericOf(257)],
    ['a count of rows that is no count', series({ r: -1 })],
    ['a column of another length than the rows', series({ r: 2 })],
    [
      'more fields than any kind has',
      series({ f: Array.from({ length: 17 }, (_, at) => value({ n: `f${String(at)}` })) }),
    ],
    [
      'more labels than a series has',
      series({ f: [time(), value({ l: Array.from({ length: 17 }, () => ['a', 'b']) })] }),
    ],
    ['a label that is no pair', series({ f: [time(), value({ l: [['a']] })] })],
    ['a label pair that is not of two strings', series({ f: [time(), value({ l: [['a', 1]] })] })],
    [
      'more subjects than a table holds',
      series({ m: { status: 'ok', subjects: Array.from({ length: 4097 }, (_, n) => ({ n })) } }),
    ],
    ['a table entry with no whole number', series({ m: { status: 'ok', subjects: [{ n: 1.5 }] } })],
    [
      'a grid that starts between two microseconds',
      series({ f: [time({ g: [1.5, 1] }), value()] }),
    ],
    ['a step between two microseconds', series({ f: [time({ d: [1.5] }), value()] })],
    ['another major version', series({ v: [2, 0] })],
    ['a minor version below zero', series({ v: [1, -1] })],
    ['a kind there is not', series({ k: 'traces' })],
    ['a type there is not', series({ f: [time(), value({ t: 'object' })] })],
    ['a grid with no step', series({ f: [time({ g: [1, 0] }), value()] })],
    ['times as a grid and as steps', series({ f: [time({ g: [1, 1], d: [1] }), value()] })],
    ['times as values', series({ f: [time({ g: [1, 1], v: [1] }), value()] })],
    ['times as nothing', series({ f: [time({}), value()] })],
    ['numbers on a grid', series({ f: [time(), value({ g: [1, 1] })] })],
    ['numbers as steps beside values', series({ f: [time(), value({ d: [1] })] })],
    ['a series without its value', series({ f: [time()] })],
    ['a series with no field and a row', series({ f: [] })],
    ['a value that is not a number', series({ f: [time(), value({ t: 'string', v: ['1'] })] })],
    ['fields out of the order of the kind', series({ f: [value(), time()] })],
    ['a field of another name', series({ f: [time({ n: 'at', g: [1, 1] }), value()] })],
    [
      'a log frame of one field',
      { k: 'logs', v: [1, 0], r: 0, f: [{ n: 'body', t: 'string', v: [] }], m: { status: 'ok' } },
    ],
    ['nothing', null],
    ['a list', []],
  ])('%s', (_, given) => {
    expect(() => decodeFrame(given)).toThrow(SignalFrameError);
  });

  it('says nothing of what it was given', () => {
    expect(() => decodeFrame(series({ k: 'a-secret-word' }))).toThrow(
      /^signals: a frame that the window cannot read$/u,
    );
  });
});

/** A numeric frame of that many rows. */
function numericOf(rows: number): unknown {
  return {
    k: 'numeric',
    v: [1, 0],
    r: rows,
    f: [
      { n: 'subject', t: 'subject', v: full(rows) },
      { n: 'x', t: 'number', v: full(rows) },
      { n: 'status', t: 'enum', v: full(rows) },
      { n: 'observedAt', t: 'time', d: full(rows) },
    ],
    m: { status: 'ok' },
  };
}

describe('a frame at a bound of the contract is read', () => {
  it('with as many points as a series holds, rows as a numeric frame holds and subjects as a table holds', () => {
    expect(decodeFrame(series({ r: 10_000, f: [time(), value({ v: full(10_000) })] })).rows).toBe(
      10_000,
    );
    expect(decodeFrame(numericOf(256)).rows).toBe(256);
    expect(
      decodeFrame(
        series({ m: { status: 'ok', subjects: Array.from({ length: 4096 }, (_, n) => ({ n })) } }),
      ).meta.subjects.size,
    ).toBe(4096);
  });

  it('of a later minor version, which only widens what a reader accepts', () => {
    expect(decodeFrame(series({ v: [1, 7] })).version).toEqual([1, 7]);
  });

  it('with no field and no row, as a frame that says something of itself alone', () => {
    expect(decodeFrame(series({ r: 0, f: [] })).fields).toEqual([]);
  });
});

describe('the times of a grid that reaches far', () => {
  it('are exact where the step times the row passes the whole numbers of a double', () => {
    const next = random(7);
    const wrong: unknown[] = [];
    for (let turn = 0; turn < 4000; turn += 1) {
      const from = -Math.floor(next() * Number.MAX_SAFE_INTEGER);
      const row = 1 + Math.floor(next() * 9_999);
      // A step whose product with the row passes 2^53 while the time it gives does not.
      const step = Math.floor(((next() * 0.99 + 1) * Number.MAX_SAFE_INTEGER) / row);
      const exact = BigInt(from) + BigInt(step) * BigInt(row);
      if (exact > BigInt(Number.MAX_SAFE_INTEGER)) {
        continue;
      }

      const read = decodeFrame(
        series({ r: row + 1, f: [time({ g: [from, step] }), value({ v: full(row + 1) })] }),
      )
        .field('time')
        ?.value(row);
      if (read !== Number(exact)) {
        wrong.push({ from, step, row, read, exact: Number(exact) });
      }
    }

    expect(wrong.length, JSON.stringify(wrong.slice(0, 2))).toBe(0);
  });
});

/** A small repeatable generator (mulberry32): the fuzz finds the same on every run. */
function random(seed: number): () => number {
  let state = seed;
  return () => {
    state = (state + 0x6d2b79f5) | 0;
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state);
    mixed = (mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed)) ^ mixed;
    return ((mixed ^ (mixed >>> 14)) >>> 0) / 4_294_967_296;
  };
}

const junk: readonly unknown[] = [
  null,
  -1,
  0,
  1.5,
  1e12,
  2 ** 53,
  '',
  '__proto__',
  'time',
  true,
  [],
  [1],
  [[]],
  {},
  { n: 0 },
  { g: [0, 1] },
];

/** Puts junk at a place of the value, or takes an entry of a list away or doubles it. */
function mutate(value: unknown, next: () => number): void {
  let parent = value as Record<string, unknown>;
  for (;;) {
    const keys = Object.keys(parent);
    const key = keys[Math.floor(next() * keys.length)];
    if (key === undefined) {
      return;
    }

    const child = parent[key];
    if (typeof child === 'object' && child !== null && next() < 0.7) {
      parent = child as Record<string, unknown>;
      continue;
    }

    if (Array.isArray(parent) && next() < 0.3) {
      if (next() < 0.5) {
        parent.splice(Number(key), 1);
      } else {
        parent.push(child);
      }
    } else {
      parent[key] = structuredClone(junk[Math.floor(next() * junk.length)]);
    }

    return;
  }
}

describe('a golden that was damaged', () => {
  it.each(names)('%s is read or refused, and what is read can be read to its end', (name) => {
    const next = random(name.length * 7919);
    for (let turn = 0; turn < 600; turn += 1) {
      const damaged: unknown = JSON.parse(wire(name));
      for (let change = 0; change <= turn % 3; change += 1) {
        mutate(damaged, next);
      }

      let frame: SignalFrame;
      try {
        frame = decodeFrame(damaged);
      } catch (error) {
        expect(error).toBeInstanceOf(SignalFrameError);
        continue;
      }

      expect(frame.rows).toBeLessThanOrEqual(10_000);
      for (const field of frame.fields) {
        for (let row = 0; row < frame.rows; row += 1) {
          const read = field.value(row);
          expect(read === null || ['number', 'string', 'boolean'].includes(typeof read)).toBe(true);
        }
      }
    }
  });
});
