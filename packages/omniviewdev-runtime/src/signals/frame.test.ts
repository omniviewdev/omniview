import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { decodeFrame, SignalFrameError, type SignalFrame } from './frame';

// The goldens are written by Go from the SDK's builders (`backend/pkg/signals/desktop/frames_golden_test.go`): each frame as the SDK's encoder writes it, and beside it what Go holds of each row.
const folder = new URL('../../../../backend/pkg/signals/desktop/testdata/frames/', import.meta.url);
const names = ['events', 'logs-stream', 'no-data', 'numeric', 'series-empty', 'series-grid', 'series-irregular', 'truncated'] as const;
const wire = (name: string): string => readFileSync(new URL(`${name}.json`, folder), 'utf8');
const decoded = (name: string): SignalFrame => decodeFrame(JSON.parse(wire(name)));

interface Held {
  readonly rows: number;
  readonly kind: string;
  readonly fields: ReadonlyArray<{ readonly name: string; readonly display: string; readonly type: string; readonly unit: string; readonly labels: ReadonlyArray<readonly [string, string]>; readonly values: readonly unknown[] }>;
}

/** Every value of every row of a field. */
const valuesOf = (frame: SignalFrame, at: number): unknown[] => Array.from({ length: frame.rows }, (_, row) => frame.fields[at]?.value(row));

describe('the goldens that Go writes', () => {
  it.each(names)('%s decodes to the values that Go holds', (name) => {
    const held = JSON.parse(readFileSync(new URL(`${name}.values.json`, folder), 'utf8')) as Held;
    const frame = decoded(name);

    expect(frame.kind).toBe(held.kind);
    expect(frame.version).toEqual([1, 0]);
    expect(frame.rows).toBe(held.rows);
    expect(frame.fields.map((field, at) => ({ name: field.name, display: field.display ?? '', type: field.type, unit: field.unit ?? '', labels: field.labels, values: valuesOf(frame, at) }))).toEqual(held.fields);
  });

  it('reads the times of a grid from the grid and of an irregular series from the sum of its steps', () => {
    const grid = decoded('series-grid').field('time');
    expect([grid?.value(0), grid?.value(1), grid?.value(5)]).toEqual([1_795_000_000_000_000, 1_795_000_015_000_000, 1_795_000_075_000_000]);
    const summed = decoded('series-irregular').field('time');
    expect([summed?.value(1), summed?.value(4)]).toEqual([1_795_000_015_000_000, 1_795_000_060_822_000]);
  });

  it('reads a null number as no value, never 0', () => {
    const value = decoded('series-grid').field('cpu_usage');
    expect([value?.value(0), value?.value(3), value?.value(1)]).toEqual([null, null, 0.125]);
  });

  it('reads a row outside the frame as no value', () => {
    const frame = decoded('series-grid');
    expect([frame.field('time')?.value(6), frame.field('time')?.value(-1), frame.field('cpu_usage')?.value(6)]).toEqual([null, null, null]);
  });

  it('keeps the meta: the status, the tables by their numbers, the window, what was cut and the sequence', () => {
    expect(decoded('no-data').meta).toMatchObject({ status: 'denied', message: 'access to the source was denied' });
    expect(decoded('no-data').fields).toEqual([]);
    expect(decoded('truncated').meta.truncated).toEqual({ truncated: true, causes: expect.arrayContaining(['rows', 'clockSkew']) });
    const logs = decoded('logs-stream').meta;
    expect(logs.seq).toBe(42);
    expect([...logs.subjects.keys()]).toEqual([7]);
    expect(logs.sources.get(11)).toMatchObject({ id: '__proto__', subject: 7, labels: [['toString', '__proto__']], timesAreSource: true });
    expect(logs.subjects.get(7)).toMatchObject({ pluginId: 'alpha', route: { connection: 'a' }, reference: { address: { id: 'one' } } });
    expect(decoded('series-irregular').meta.window).toEqual({ from: 1_795_000_000_000_000, to: 1_795_000_076_370_000 });
  });
});

describe('words of a plugin are data', () => {
  it('a label, a field name and a source id named __proto__ stay what they are', () => {
    const frame = decodeFrame(JSON.parse('{"k":"logs","v":[1,0],"r":1,"f":[{"n":"__proto__","t":"string","l":[["__proto__","constructor"]],"v":["x"]}],"m":{"status":"ok","sources":[{"n":0,"id":"__proto__","subject":0,"labels":[["__proto__","x"]],"timesAreSource":false}]}}'));

    expect(frame.field('__proto__')?.value(0)).toBe('x');
    expect(frame.field('__proto__')?.labels).toEqual([['__proto__', 'constructor']]);
    expect(frame.field('constructor')).toBeUndefined();
    expect(frame.meta.sources.get(0)?.id).toBe('__proto__');
  });
});

/** A frame of one time field, with what a test says of it. */
const frameOf = (over: Record<string, unknown>): unknown => ({ k: 'series', v: [1, 0], r: 1, f: [{ n: 'time', t: 'time', g: [1, 1] }], m: { status: 'ok' }, ...over });

describe('a frame over the bounds of the contract is refused before anything is made of it', () => {
  it.each([
    ['more points than a series holds', frameOf({ r: 10_001 })],
    ['a count of rows that would not fit in memory', frameOf({ r: 1e12, f: [{ n: 'time', t: 'time', d: [1] }] })],
    ['more rows than a numeric frame holds', frameOf({ k: 'numeric', r: 257 })],
    ['a count of rows that is no count', frameOf({ r: -1 })],
    ['a column of another length than the rows', frameOf({ r: 2, f: [{ n: 'time', t: 'time', d: [1] }] })],
    ['more fields than any kind has', frameOf({ f: Array.from({ length: 17 }, (_, at) => ({ n: `f${String(at)}`, t: 'number', v: [1] })) })],
    ['more labels than a series has', frameOf({ f: [{ n: 'x', t: 'number', v: [1], l: Array.from({ length: 17 }, () => ['a', 'b']) }] })],
    ['more subjects than a table holds', frameOf({ m: { status: 'ok', subjects: Array.from({ length: 4097 }, (_, n) => ({ n })) } })],
    ['another major version', frameOf({ v: [2, 0] })],
    ['a kind there is not', frameOf({ k: 'traces' })],
    ['a type there is not', frameOf({ f: [{ n: 'x', t: 'object', v: [1] }] })],
    ['a grid with no step', frameOf({ f: [{ n: 'time', t: 'time', g: [1, 0] }] })],
    ['nothing', null],
    ['a list', []],
  ])('%s', (_, given) => {
    expect(() => decodeFrame(given)).toThrow(SignalFrameError);
  });

  it('says nothing of what it was given', () => {
    expect(() => decodeFrame(frameOf({ k: 'a-secret-word' }))).toThrow(/^signals: a frame that the window cannot read$/u);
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

const junk: readonly unknown[] = [null, -1, 0, 1.5, 1e12, 2 ** 53, '', '__proto__', 'time', true, [], [1], [[]], {}, { n: 0 }, { g: [0, 1] }];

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
          expect(['number', 'string', 'boolean', 'object']).toContain(typeof field.value(row));
        }
      }
    }
  });
});
