import { describe, expect, it, vi } from 'vitest';
import {
  matchesExtension,
  projectExtension,
  sameInput,
  type ProjectionRule,
} from './extensionProjection';

const live = () => true;
const one: ProjectionRule = {
  fields: { fact: 'string' },
  optional: [],
  effective: ['fact'],
  when: undefined,
};

describe('one binding’s effective scalar projection', () => {
  it('never enumerates the context or reads, measures, or invokes a member outside the effective set, even for an empty set', () => {
    const denied = vi.fn(() => {
      throw Error('denied');
    });
    const touched: PropertyKey[] = [];
    const context = new Proxy(
      Object.defineProperty({ fact: 'allowed' }, 'private', { get: denied }),
      {
        getOwnPropertyDescriptor(target, key) {
          touched.push(key);
          return Reflect.getOwnPropertyDescriptor(target, key);
        },
        ownKeys: denied,
        get: denied,
        getPrototypeOf: denied,
        has: denied,
      },
    );
    const empty = projectExtension({ ...one, effective: [] }, context, live)!;
    expect(Object.keys(empty)).toEqual([]);
    expect(touched).toEqual([]);
    expect(Object.getPrototypeOf(empty)).toBeNull();
    expect(Object.isFrozen(empty)).toBe(true);
    expect(projectExtension(one, context, live)).toEqual({ fact: 'allowed' });
    expect(touched).toEqual(['fact']);
    expect(denied).not.toHaveBeenCalled();
  });

  it('distinguishes optional absence from inherited, hidden, accessor, malformed and missing required values', () => {
    expect(projectExtension(one, {}, live)).toBeUndefined();
    const optional = { ...one, optional: ['fact'] };
    expect(projectExtension(optional, {}, live)).toEqual({});
    const getter = vi.fn(() => 'private');
    for (const context of [
      Object.create({ fact: 'inherited' }),
      Object.defineProperty({}, 'fact', { value: 'hidden' }),
      Object.defineProperty({}, 'fact', { enumerable: true, get: getter }),
      { fact: undefined },
      { fact: null },
      { fact: { credentials: true } },
      [],
      null,
      'not an outlet',
    ]) {
      expect(projectExtension(one, context, live)).toBeUndefined();
      expect(projectExtension(optional, context, live)).toBeUndefined();
    }

    expect(getter).not.toHaveBeenCalled();
    const number: ProjectionRule = { ...one, fields: { fact: 'number' } };
    for (const value of [NaN, Infinity, -Infinity, '0', 0n]) {
      expect(projectExtension(number, { fact: value }, live)).toBeUndefined();
    }

    expect(projectExtension(number, { fact: -0 }, live)?.fact).toBe(-0);
    expect(projectExtension(one, { fact: 'x'.repeat(4096) }, live)?.fact).toHaveLength(4096);
    expect(projectExtension(one, { fact: 'x'.repeat(4097) }, live)).toBeUndefined();
  });

  it('honors the compact JSON UTF-8 budget at N and N+1, including escaped controls and multi-byte scalars', () => {
    const rule: ProjectionRule = {
      fields: { a: 'string', b: 'string', c: 'string', d: 'string' },
      effective: ['a', 'b', 'c', 'd'],
      optional: [],
      when: undefined,
    };
    const values = {
      a: '\u0001'.repeat(1000),
      b: 'é'.repeat(2000),
      c: '\u{10000}'.repeat(1000),
      d: '',
    };
    values.d = 'x'.repeat(16 * 1024 - Buffer.byteLength(JSON.stringify(values), 'utf8'));
    expect(projectExtension(rule, values, live)).toEqual(values);
    values.d += 'x';
    expect(projectExtension(rule, values, live)).toBeUndefined();
  });

  it('establishes that every tested field is effective before reading a value, then tests the conjunction using exact types and values; empty string and zero can match', () => {
    const tested: ProjectionRule = {
      fields: { a: 'string', b: 'number', c: 'string' },
      optional: ['c'],
      effective: ['a', 'b', 'c'],
      when: [
        { field: 'a', equals: '' },
        { field: 'b', equals: 0 },
      ],
    };
    const descriptors = vi.fn(Reflect.getOwnPropertyDescriptor);
    const context = new Proxy({ a: '', b: 0 }, { getOwnPropertyDescriptor: descriptors });
    expect(matchesExtension({ ...tested, effective: ['a'] }, context, live)).toBe(false);
    expect(descriptors).not.toHaveBeenCalled();
    expect(matchesExtension(tested, context, live)).toBe(true);
    expect(descriptors.mock.calls.map(([, key]) => key)).toEqual(['a', 'b']);
    expect(matchesExtension(tested, { a: '', b: '0' }, live)).toBe(false);
    expect(matchesExtension(tested, { a: '' }, live)).toBe(false);
    expect(projectExtension(tested, context, live)).toEqual({ a: '', b: 0 });
  });

  it('rechecks the lease after a proxy has trap and never inspects a thrown value', () => {
    const inspect = vi.fn(() => {
      throw new Error('inspected raw throw');
    });
    const raw = new Proxy(new Error('owner fault'), { get: inspect });
    expect(
      projectExtension(
        one,
        new Proxy(
          {},
          {
            getOwnPropertyDescriptor() {
              throw raw;
            },
          },
        ),
        live,
      ),
    ).toBeUndefined();
    expect(inspect).not.toHaveBeenCalled();
    const rule: ProjectionRule = {
      fields: { first: 'string', next: 'string' },
      optional: ['first'],
      effective: ['first', 'next'],
      when: undefined,
    };
    let active = true;
    const touched: PropertyKey[] = [];
    const context = new Proxy(
      { next: 'withdrawn' },
      {
        getOwnPropertyDescriptor(target, key) {
          touched.push(key);
          return Reflect.getOwnPropertyDescriptor(target, key);
        },
        has() {
          active = false;
          return false;
        },
      },
    );
    expect(projectExtension(rule, context, () => active)).toBeUndefined();
    expect(touched).toEqual(['first']);
  });
});

describe('a list fact in a projection', () => {
  const tags: ProjectionRule = {
    fields: { tags: 'list' },
    optional: [],
    effective: ['tags'],
    when: undefined,
  };
  const on: ProjectionRule = { ...tags, when: [{ field: 'tags', includes: 'on' }] };
  const strings = (count: number, text = 'a') => Array.from({ length: count }, () => text);

  it('copies an own array of strings into a frozen one and keeps an empty list and an empty string', () => {
    const source = ['a', '', 'é'.repeat(256)];
    const copy = projectExtension(tags, { tags: source }, live)?.tags as readonly string[];
    expect(copy).toEqual(source);
    expect(copy).not.toBe(source);
    expect(Object.isFrozen(copy)).toBe(true);
    expect(projectExtension(tags, { tags: [] }, live)).toEqual({ tags: [] });
  });

  const getter = vi.fn(() => 'private');
  it.each([
    ['65 strings', strings(65)],
    ['a string of 257 units', ['x'.repeat(257)]],
    ['a number', [1]],
    ['a null', [null]],
    ['an object', [{}]],
    ['a nested list', [['a']]],
    ['a hole', Object.assign([], { 1: 'a' })],
    ['a hidden element', Object.defineProperty([], '0', { value: 'a', enumerable: false })],
    ['an accessor element', Object.defineProperty([], '0', { enumerable: true, get: getter })],
    ['a string for a list', 'on'],
    ['an array-like', { length: 1, 0: 'a' }],
    ['null for the list', null],
  ])('refuses %s, and never coerces it into a list', (_name, value) => {
    expect(projectExtension(tags, { tags: value }, live)).toBeUndefined();
    expect(matchesExtension(on, { tags: value }, live)).toBe(false);
    expect(getter).not.toHaveBeenCalled();
  });

  it('accepts 64 strings and a string of 256 units at the edge', () => {
    expect(projectExtension(tags, { tags: strings(64) }, live)?.tags).toHaveLength(64);
    expect(matchesExtension(on, { tags: [...strings(63), 'on'] }, live)).toBe(true);
    expect(projectExtension(tags, { tags: ['x'.repeat(256)] }, live)?.tags).toEqual([
      'x'.repeat(256),
    ]);
  });

  it('counts a list against the 16 KiB projection bound, at N and N+1', () => {
    const long = 'x'.repeat(256); // 258 bytes as JSON: 63 of them fit beside the field's name and 64 do not.
    expect(projectExtension(tags, { tags: strings(63, long) }, live)?.tags).toHaveLength(63);
    expect(projectExtension(tags, { tags: strings(64, long) }, live)).toBeUndefined();
  });

  it('tests membership of one exact string: no prefix, no case folding, and a missing list never matches', () => {
    for (const [value, matches] of [
      [['on'], true],
      [['off', 'on'], true],
      [['ON'], false],
      [['o'], false],
      [['one'], false],
      [[], false],
    ] as const) {
      expect(matchesExtension(on, { tags: value }, live)).toBe(matches);
    }

    expect(matchesExtension(on, {}, live)).toBe(false);
  });

  it('never matches a test of the other kind, and reads nothing for it', () => {
    const reads: PropertyKey[] = [];
    const context = new Proxy(
      { tags: ['on'] },
      {
        getOwnPropertyDescriptor(target, key) {
          reads.push(key);
          return Reflect.getOwnPropertyDescriptor(target, key);
        },
      },
    );
    expect(matchesExtension({ ...on, fields: { tags: 'string' } }, context, live)).toBe(false);
    expect(
      matchesExtension({ ...on, when: [{ field: 'tags', equals: 'on' }] }, context, live),
    ).toBe(false);
    expect(reads).toEqual([]);
  });

  it('reads the tested facts in order, and no other fact once one does not match', () => {
    const rule: ProjectionRule = {
      fields: { kind: 'string', tags: 'list', other: 'list' },
      optional: [],
      effective: ['kind', 'tags', 'other'],
      when: [
        { field: 'kind', equals: 'item' },
        { field: 'tags', includes: 'on' },
      ],
    };
    const reads: PropertyKey[] = [];
    const around = (value: Record<string, unknown>) =>
      new Proxy(value, {
        getOwnPropertyDescriptor(target, key) {
          reads.push(key);
          return Reflect.getOwnPropertyDescriptor(target, key);
        },
      });
    expect(matchesExtension(rule, around({ kind: 'item', tags: ['on'], other: ['x'] }), live)).toBe(
      true,
    );
    expect(reads).toEqual(['kind', 'tags']);
    reads.length = 0;
    expect(
      matchesExtension(rule, around({ kind: 'other', tags: ['on'], other: ['x'] }), live),
    ).toBe(false);
    expect(reads).toEqual(['kind']);
  });

  it('rechecks the lease after every element it reads from a list', () => {
    let active = true;
    const read: PropertyKey[] = [];
    const list = new Proxy(['a', 'b', 'c'], {
      getOwnPropertyDescriptor(target, key) {
        read.push(key);
        if (key === '1') {
          active = false;
        }

        return Reflect.getOwnPropertyDescriptor(target, key);
      },
    });
    expect(projectExtension(tags, { tags: list }, () => active)).toBeUndefined();
    expect(read).toEqual(['length', '0', '1']);
  });

  it('compares lists element by element: a fresh copy of an equal list is the same fact, and a list is never its one string', () => {
    const copy = (value: readonly string[]) => projectExtension(tags, { tags: value }, live)!;
    expect(sameInput(copy(['a', 'b']), copy(['a', 'b']))).toBe(true);
    expect(sameInput(copy([]), copy([]))).toBe(true);
    for (const other of [['b', 'a'], ['a'], ['a', 'b', 'c'], ['a', 'c']]) {
      expect(sameInput(copy(['a', 'b']), copy(other))).toBe(false);
    }

    expect(sameInput({ tags: ['a'] }, { tags: 'a' })).toBe(false);
    expect(sameInput({ tags: 'a' }, { tags: ['a'] })).toBe(false);
  });
});

describe('a test of the resource or of the connection', () => {
  const served = { serves: [{ provider: 'acme', type: 'widgets:/cogs' }] };

  it.each([
    ['the type', { type: [{ provider: 'acme', type: '*' }] }],
    ['a label', { label: 'tier', equals: 'web' }],
    ['what is served', served],
  ])(
    'of %s holds only where it is answered, and then beside whatever else holds',
    (_name, asked) => {
      for (const when of [
        [asked],
        [{ field: 'fact', equals: 'a' }, asked],
        [{ linked: 'widgets' }, asked],
      ]) {
        const rule: ProjectionRule = { ...one, when };
        const unanswered = (test: { readonly linked?: string }) => test.linked !== undefined;
        expect(matchesExtension(rule, { fact: 'a' }, live, unanswered)).toBe(false);
        expect(projectExtension(rule, { fact: 'a' }, live, undefined, unanswered)).toBeUndefined();
        expect(matchesExtension(rule, { fact: 'a' }, live)).toBe(false);
        expect(matchesExtension(rule, { fact: 'a' }, live, () => true)).toBe(true);
      }
    },
  );
});
