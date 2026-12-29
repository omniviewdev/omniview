import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { CellKind } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { admitCell, CELL_LIMITS, CELL_VOCABULARY, type CellRefusal } from './cell.js';

// The golden corpus: `cell-corpus/valid/<kind>-<n>.json` holds a cell, `cell-corpus/invalid/<name>-<n>.json` holds `{"refusal": <code>, "value": <what a plugin sent>}`. The Go projection of cells is written against the same
// files, so a change to what a cell may be changes a file here first. The names are invented (orders, regions); the host knows no plugin.

const KINDS: Readonly<Record<CellKind, true>> = {
  text: true,
  status: true,
  age: true,
  elapsed: true,
  time: true,
  ref: true,
  none: true,
  number: true,
  quantity: true,
  ratio: true,
  tags: true,
  bool: true,
  finding: true,
  mark: true,
  sparkline: true,
  stackbar: true,
};
const CODES: readonly CellRefusal[] = ['kind', 'field', 'cap', 'unit', 'role'];

type Entry = { readonly file: string; readonly name: string; readonly json: unknown };
type Refused = {
  readonly file: string;
  readonly name: string;
  readonly refusal: CellRefusal;
  readonly value: unknown;
};

function load(directory: 'valid' | 'invalid'): readonly Entry[] {
  // A path and not a `URL`: the test environment has its own `URL`, which `fs` does not take.
  const where = join(dirname(fileURLToPath(import.meta.url)), 'cell-corpus', directory);
  return readdirSync(where)
    .filter((file) => file.endsWith('.json'))
    .sort()
    .map((file) => ({
      file: `${directory}/${file}`,
      name: file.replace(/-\d+\.json$/, ''),
      json: JSON.parse(readFileSync(join(where, file), 'utf8')) as unknown,
    }));
}

/** What a file of the invalid directory holds: the code and the value, and no other member. */
function refusedBy({ file, name, json }: Entry): Refused {
  if (
    typeof json !== 'object' ||
    json === null ||
    !('refusal' in json) ||
    !('value' in json) ||
    Object.keys(json).length !== 2
  ) {
    throw new TypeError(`${file} is not {"refusal", "value"}`);
  }

  const refusal = CODES.find((code) => code === json.refusal);
  if (refusal === undefined) {
    throw new TypeError(`${file} names a code that is not one of the five`);
  }

  return { file, name, refusal, value: json.value };
}

const VALID = load('valid');
const INVALID = load('invalid').map(refusedBy);

/** What a value measures, by sort: a text's length, a list's length, how many members an object has, and the length of a member's name. */
function measures(value: unknown, into = new Set<string>()): Set<string> {
  if (typeof value === 'string') {
    into.add(`string:${String(value.length)}`);
  } else if (Array.isArray(value)) {
    into.add(`list:${String(value.length)}`);
    for (const item of value) {
      measures(item, into);
    }
  } else if (typeof value === 'object' && value !== null) {
    into.add(`keys:${String(Object.keys(value).length)}`);
    for (const [name, member] of Object.entries(value)) {
      into.add(`name:${String(name.length)}`);
      measures(member, into);
    }
  }

  return into;
}

// What each limit bounds, so that the corpus can be asked for a file at it and a file over it. A limit added to `CELL_LIMITS` and left out here does not compile, and the corpus is then missing a file.
const BOUNDS = {
  word: 'string',
  text: 'string',
  tip: 'string',
  tags: 'list',
  thresholds: 'list',
  sparkline: 'list',
  stackbar: 'list',
  page: 'string',
  scope: 'list',
  params: 'keys',
  paramName: 'name',
  paramValue: 'string',
} as const satisfies Record<keyof typeof CELL_LIMITS, 'string' | 'list' | 'keys' | 'name'>;

describe('admitCell against the corpus', () => {
  it('names the vocabulary once, and a cell carries no name of it', () => {
    expect(CELL_VOCABULARY).toBe('omniview.cell/v1');
  });

  it.each(VALID.map((entry) => [entry.file, entry] as const))(
    'admits %s and hands back the same object',
    (_file, entry) => {
      expect(admitCell(entry.json)).toBe(entry.json);
      expect(entry.json).toMatchObject({ kind: entry.name });
    },
  );

  it.each(INVALID.map((entry) => [entry.file, entry] as const))(
    'refuses %s with the code it names',
    (_file, entry) => {
      expect(admitCell(entry.value)).toBe(entry.refusal);
    },
  );

  it('holds three valid and three invalid files of every kind', () => {
    for (const kind of Object.keys(KINDS)) {
      expect(
        VALID.filter((entry) => entry.name === kind).length,
        `valid ${kind}`,
      ).toBeGreaterThanOrEqual(3);
      expect(
        INVALID.filter((entry) => entry.name === kind).length,
        `invalid ${kind}`,
      ).toBeGreaterThanOrEqual(3);
    }

    // The files of a name that is not a kind are the values that are no cell at all.
    for (const entry of INVALID.filter((each) => !(each.name in KINDS))) {
      expect(entry.refusal, entry.file).toBe('kind');
    }

    expect(VALID.filter((entry) => !(entry.name in KINDS))).toEqual([]);
  });

  it('has a file for every refusal code', () => {
    for (const code of CODES) {
      expect(
        INVALID.some((entry) => entry.refusal === code),
        code,
      ).toBe(true);
    }
  });

  it('has, for every limit, a valid file exactly at it and a refused file one over it', () => {
    for (const [limit, bound] of Object.entries(BOUNDS)) {
      const size = CELL_LIMITS[limit as keyof typeof CELL_LIMITS];
      expect(
        VALID.some((entry) => measures(entry.json).has(`${bound}:${String(size)}`)),
        `${limit} at ${String(size)}`,
      ).toBe(true);
      expect(
        INVALID.some(
          (entry) =>
            entry.refusal === 'cap' && measures(entry.value).has(`${bound}:${String(size + 1)}`),
        ),
        `${limit} over ${String(size)}`,
      ).toBe(true);
    }
  });
});

describe('admitCell', () => {
  it("refuses what is no object, and a kind that is not the vocabulary's, even one that an object has as a member", () => {
    for (const value of [
      undefined,
      null,
      'text',
      7,
      true,
      [],
      [{ kind: 'text', text: 'a' }],
      () => undefined,
      new Date(0),
    ]) {
      expect(admitCell(value)).toBe('kind');
    }

    for (const kind of [
      'constructor',
      '__proto__',
      'toString',
      'hasOwnProperty',
      'Text',
      ' text',
      'text ',
    ]) {
      expect(admitCell({ kind, text: 'a' }), kind).toBe('kind');
    }
  });

  it('refuses a member that is no field of its kind, a prototype name included, and reads a member left undefined as left out', () => {
    expect(admitCell({ kind: 'text', text: 'a', constructor: 'b' })).toBe('field');
    expect(admitCell(JSON.parse('{"kind":"text","text":"a","__proto__":{"tip":"b"}}'))).toBe(
      'field',
    );
    expect(admitCell({ kind: 'text', text: 'a', tip: undefined })).toEqual({
      kind: 'text',
      text: 'a',
      tip: undefined,
    });
    expect(admitCell({ kind: 'text', text: undefined })).toBe('field');
    expect(admitCell({ kind: 'tags', items: [{ text: 'a', key: 'b' }] })).toBe('field');
    expect(admitCell({ kind: 'tags', items: [{ kind: 'text', text: 'a' }] })).toBe('field');
  });

  it('says the first fault it reads and never what the plugin sent', () => {
    const refusal = admitCell({ kind: 'status', label: 'a'.repeat(129), role: 'nothing' });
    expect(refusal).toBe('cap');
    expect(CODES).toContain(refusal);
    expect(
      admitCell({ kind: 'status', label: 'Running', role: 'nothing', color: 'a'.repeat(129) }),
    ).toBe('role');
  });

  it('refuses a list that has a hole, and a number that is not finite', () => {
    expect(admitCell({ kind: 'tags', items: [{ text: 'a' }, undefined] })).toBe('field');
    expect(admitCell({ kind: 'sparkline', label: 'Requests', values: [1, Number.NaN] })).toBe(
      'field',
    );
    expect(admitCell({ kind: 'number', value: Number.POSITIVE_INFINITY })).toBe('field');
    expect(admitCell({ kind: 'age', at: Number.NaN })).toBe('field');
  });
});
