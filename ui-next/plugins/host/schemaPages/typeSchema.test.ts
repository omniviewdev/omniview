import { jsonToValue } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { brokenLimits } from './refused';
import {
  formModelOf,
  formValueOf,
  placeWords,
  readOnlyChange,
  type FormModelRead,
} from './typeSchema';

const ref = (id: number) => ({ $ref: `#/definitions/n${String(id)}` });
// The shape the host renders: nodes by number, the whole type at `$ref`, a reference with words of its own as an `allOf`.
const document = {
  $ref: '#/definitions/n1',
  definitions: {
    n1: {
      type: 'object',
      required: ['config'],
      properties: { config: ref(2), status: ref(7), locked: ref(9), items: ref(10) },
    },
    n2: { allOf: [ref(3)], description: 'How it is set.' },
    n3: {
      type: 'object',
      required: ['size'],
      properties: {
        size: ref(4),
        peer: ref(5),
        mode: ref(6),
        labels: ref(8),
        again: ref(2),
        token: ref(12),
      },
    },
    n4: { type: 'integer' },
    n5: { type: 'string', readOnly: true },
    n6: { type: 'string', enum: ['fast', 'slow'] },
    n7: { type: 'object', properties: { phase: ref(13) } },
    n8: { type: 'object', additionalProperties: ref(13) },
    n9: { allOf: [ref(13)], readOnly: true },
    n10: { type: 'array', items: ref(11) },
    n11: { type: 'object', properties: { name: ref(13), seen: ref(5) } },
    n12: { type: 'string', writeOnly: true },
    n13: { type: 'string' },
  },
};

const value = jsonToValue;

const empty = value({});
const fieldsOf = (model: FormModelRead) => (typeof model === 'object' ? model.fields : []);

describe('the form of a type', () => {
  it('has the fields of the schema through its references, with what it says of each', () => {
    const model = formModelOf(document, [['status']], value({ config: { token: 'held' } }));
    expect(fieldsOf(model).map((field) => [field.name, field.readOnly ?? false])).toEqual([
      ['config', false],
      ['status', true],
      ['locked', true],
      ['items', false],
    ]);
    const [config] = fieldsOf(model);
    expect(config).toMatchObject({ types: ['object'], description: 'How it is set.' });
    expect(
      config?.children?.map((field) => [
        field.name,
        field.readOnly ?? false,
        field.writeOnly ?? false,
        field.required ?? false,
      ]),
    ).toEqual([
      ['size', false, false, true],
      ['peer', true, false, false],
      ['mode', false, false, false],
      ['labels', false, false, false],
      ['again', false, false, false],
      ['token', false, true, false],
    ]);
    expect(config?.children?.[2]?.enum).toEqual(['fast', 'slow']);
    expect(config?.children?.[3]?.additional).toMatchObject({ types: ['string'] });
    // A type that holds itself ends at the place where it comes back.
    expect(config?.children?.[4]?.children).toBeUndefined();
  });

  it('is none for a schema that draws more fields than a form holds', () => {
    const wide = Object.fromEntries(
      Array.from({ length: 80 }, (_, at) => [`f${String(at)}`, ref(2)]),
    );
    const wider = Object.fromEntries(
      Array.from({ length: 80 }, (_, at) => [`g${String(at)}`, ref(3)]),
    );
    expect(
      formModelOf(
        {
          $ref: '#/definitions/n1',
          definitions: {
            n1: { type: 'object', properties: wide },
            n2: { type: 'object', properties: wider },
            n3: { type: 'string' },
          },
        },
        [],
        empty,
      ),
    ).toBeUndefined();
  });

  it('does not ask for a write-only value that the record does not hold', () => {
    const secret = {
      $ref: '#/definitions/n1',
      definitions: {
        n1: {
          type: 'object',
          required: ['token', 'name'],
          properties: { token: ref(2), name: ref(3) },
        },
        n2: { type: 'string', writeOnly: true },
        n3: { type: 'string' },
      },
    };
    const required = (body: unknown) =>
      fieldsOf(formModelOf(secret, [], value(body))).map((field) => field.required ?? false);
    expect(required({ name: 'n' })).toEqual([false, true]);
    expect(required({ name: 'n', token: 't' })).toEqual([true, true]);
  });

  // A union says a member is the server's in one of its ways: the form takes the careful reading.
  const union = {
    $ref: '#/definitions/n1',
    definitions: {
      n1: { type: 'object', properties: { held: ref(2), part: ref(3), either: ref(6) } },
      n2: { type: 'string', anyOf: [{ readOnly: true }, {}] },
      n3: {
        type: 'object',
        properties: { size: ref(4), owner: ref(5) },
        oneOf: [
          { properties: { owner: { readOnly: true } } },
          { properties: { size: { writeOnly: true } } },
        ],
      },
      n4: { type: 'integer' },
      n5: { type: 'string' },
      n6: { anyOf: [ref(4), ref(7)] },
      n7: { type: 'object', properties: { seen: { type: 'string', readOnly: true } } },
    },
  };

  it("reads what any branch of a union says is the server's or write-only", () => {
    const [held, part, either] = fieldsOf(formModelOf(union, [], empty));
    expect(held).toMatchObject({ name: 'held', readOnly: true });
    expect(
      part?.children?.map((field) => [
        field.name,
        field.readOnly ?? false,
        field.writeOnly ?? false,
      ]),
    ).toEqual([
      ['size', false, true],
      ['owner', true, false],
    ]);
    // A branch decides no shape: a field with no type of its own takes any value.
    expect(either).toEqual({ name: 'either', label: 'Either' });
    expect(
      readOnlyChange(value({ part: { owner: 'a' } }), value({ part: { owner: 'b' } }), [], union),
    ).toBe('/part/owner');
    expect(
      readOnlyChange(value({ either: { seen: 'a' } }), value({ either: { seen: 'b' } }), [], union),
    ).toBe('/either/seen');
  });

  it('says the names of a place by the words of the form, and a key of a value as it is written', () => {
    const document = {
      type: 'object',
      properties: {
        spec: {
          type: 'object',
          properties: {
            dnsNames: { type: 'array', items: { type: 'string' } },
            byName: { type: 'object', additionalProperties: { type: 'string' } },
          },
        },
      },
    };
    const read = formModelOf(document, [], empty);
    const say = typeof read === 'object' ? placeWords(read.fields) : undefined;
    expect(say?.(['spec', 'dnsNames', '1'])).toEqual(['Spec', 'DNS names', 'Item 2']);
    expect(say?.(['spec', 'byName', 'fooBar'])).toEqual(['Spec', 'By name', 'fooBar']);
    expect(say?.(['spec', 'unknownThing'])).toEqual(['Spec', 'unknownThing']);
  });

  it('says a field by the words of the object page, and by its title where the schema gives one', () => {
    const document = {
      type: 'object',
      properties: {
        dnsNames: { type: 'string' },
        hostIPs: { type: 'string' },
        size: { type: 'string', title: 'How big' },
      },
    };
    expect(fieldsOf(formModelOf(document, [], empty)).map((field) => field.label)).toEqual([
      'DNS names',
      'Host IPs',
      'How big',
    ]);
  });

  it('is not made of a schema that it cannot read whole', () => {
    const deep = Object.fromEntries(
      Array.from({ length: 400 }, (_, at) => [
        `n${String(at + 2)}`,
        at === 399 ? { type: 'string', readOnly: true } : { allOf: [ref(at + 3)] },
      ]),
    );
    expect(
      formModelOf(
        {
          $ref: '#/definitions/n1',
          definitions: { n1: { type: 'object', properties: { far: ref(2) } }, ...deep },
        },
        [],
        empty,
      ),
    ).toBe('incomplete');
  });

  it('holds the values of the record, and none when a whole number cannot be held exactly', () => {
    expect(formValueOf(value({ config: { size: 3n, ratio: 0.5 }, list: [true, null] }))).toEqual({
      config: { size: 3, ratio: 0.5 },
      list: [true, null],
    });
    expect(formValueOf(value({ config: { size: 9007199254740993n } }))).toBeUndefined();
    // A double that reads as a whole number past what a number holds exactly is no value of a form either.
    expect(
      formValueOf({ kind: 'map', value: { size: { kind: 'double', value: 1e18 } } }),
    ).toBeUndefined();
  });
});

describe('a change of what the server owns', () => {
  const stored = value({
    config: { size: 3n, peer: 'a', again: { peer: 'b' } },
    status: { phase: 'On' },
    locked: 'x',
    items: [
      { name: 'one', seen: 's1' },
      { name: 'two', seen: 's2' },
    ],
  });
  const change = (next: unknown, paths: ReadonlyArray<readonly string[]> = [['status']]) =>
    readOnlyChange(stored, value(next), paths, document);
  const base = {
    config: { size: 3n, peer: 'a', again: { peer: 'b' } },
    status: { phase: 'On' },
    locked: 'x',
    items: [
      { name: 'one', seen: 's1' },
      { name: 'two', seen: 's2' },
    ],
  };

  it.each<[string, unknown, string]>([
    ['a path the type names', { ...base, status: { phase: 'Off' } }, '/status'],
    [
      'a path the type names, taken away',
      { config: base.config, locked: 'x', items: base.items },
      '/status',
    ],
    [
      'a field the schema marks, through references',
      { ...base, config: { ...base.config, peer: 'z' } },
      '/config/peer',
    ],
    [
      'a field the schema marks, at a place the type comes back to',
      { ...base, config: { ...base.config, again: { peer: 'z' } } },
      '/config/again/peer',
    ],
    ['a field marked beside its reference', { ...base, locked: 'y' }, '/locked'],
    [
      'a marked field taken away with what holds it',
      { status: base.status, locked: 'x', items: base.items },
      '/config/peer',
    ],
    [
      'a marked field of an element of a list',
      { ...base, items: [{ name: 'one', seen: 'mine' }, base.items[1]] },
      '/items/0/seen',
    ],
    [
      'a marked field written into a new element',
      { ...base, items: [...base.items, { name: 'three', seen: 'mine' }] },
      '/items/2/seen',
    ],
  ])('is found: %s', (_case, next, pointer) => {
    expect(change(next)).toBe(pointer);
  });

  it("is not found in a change of what is the person's", () => {
    expect(change(base)).toBeUndefined();
    expect(
      change({ ...base, config: { ...base.config, size: 4n }, items: [base.items[0]] }),
    ).toBeUndefined();
  });

  const [one, two] = base.items;
  it.each<[string, readonly unknown[]]>([
    ['the first element taken away', [two]],
    ['an element put first', [{ name: 'zero' }, one, two]],
    ['two elements swapped', [two, one]],
    ['two swapped and one renamed', [{ ...two, name: 'other' }, one]],
  ])('is not found in %s', (_case, items) => {
    expect(change({ ...base, items })).toBeUndefined();
  });

  it.each<[string, readonly unknown[], string]>([
    ['a server value taken from an element that stays', [{ name: 'one' }, two], '/items/0/seen'],
    [
      'a server value copied into a second element',
      [one, two, { name: 'three', seen: 's1' }],
      '/items/2/seen',
    ],
  ])('is found: %s', (_case, items, pointer) => {
    expect(change({ ...base, items })).toBe(pointer);
  });

  // A list in each element of a list: what the server owns of a slot is what it owns of its ports.
  const nested = {
    $ref: '#/definitions/n1',
    definitions: {
      n1: { type: 'object', properties: { slots: { type: 'array', items: ref(2) } } },
      n2: { type: 'object', properties: { name: ref(4), ports: { type: 'array', items: ref(3) } } },
      n3: { type: 'object', properties: { n: ref(5), serial: { type: 'string', readOnly: true } } },
      n4: { type: 'string' },
      n5: { type: 'integer' },
    },
  };
  const port = (n: number) => ({ n: BigInt(n), serial: `s${String(n)}` });
  const slots = [
    { name: 'a', ports: [port(1), port(2)] },
    { name: 'b', ports: [port(3), port(4)] },
  ] as const;
  const [first, second] = slots;
  const changed = (next: readonly unknown[]) =>
    readOnlyChange(value({ slots }), value({ slots: next }), [], nested);

  it.each<[string, readonly unknown[]]>([
    ['the first element of a list in an element', [{ name: 'a', ports: [port(2)] }, second]],
    ['the last element of a list in an element', [first, { name: 'b', ports: [port(3)] }]],
    ['every element of a list in an element', [{ name: 'a', ports: [] }, second]],
    [
      'an element, and an element of a list in the one that stays',
      [{ name: 'b', ports: [port(4)] }],
    ],
    [
      'an element of a list in each of two elements that swap places',
      [
        { name: 'b', ports: [port(3)] },
        { name: 'a', ports: [port(2)] },
      ],
    ],
  ])('is not found when the person takes away %s', (_case, next) => {
    expect(changed(next)).toBeUndefined();
  });

  it.each<[string, readonly unknown[], string]>([
    [
      'written where an element of a nested list was also taken away',
      [{ name: 'a', ports: [{ n: 2n, serial: 'mine' }] }, second],
      '/slots/0/ports/0/serial',
    ],
    [
      'moved from one element into another',
      [
        { name: 'a', ports: [port(1), port(3)] },
        { name: 'b', ports: [port(4)] },
      ],
      '/slots/0',
    ],
  ])('is found when a server value is %s', (_case, next, pointer) => {
    expect(changed(next)).toContain(pointer);
  });

  it('holds the paths of the type where there is no schema', () => {
    expect(
      readOnlyChange(stored, value({ ...base, status: { phase: 'Off' } }), [['status']], undefined),
    ).toBe('/status');
  });
});

describe('the limits a changed value breaks', () => {
  const document = {
    $ref: '#/definitions/n1',
    definitions: {
      n1: {
        type: 'object',
        maxProperties: 9,
        properties: {
          a: { allOf: [{ $ref: '#/definitions/n2' }, { maximum: 5 }] },
          b: { anyOf: [{ maximum: 1 }, {}] },
          c: { $ref: '#/definitions/n3' },
          d: { exclusiveMinimum: 0 },
          e: { pattern: '^x$' },
        },
      },
      n2: { type: 'integer', maximum: 7 },
      n3: { type: 'string', maxLength: 1 },
    },
  };
  const broken = (before: unknown, after: unknown) =>
    brokenLimits(document, jsonToValue(before), jsonToValue(after));

  it('says the strictest limit of a place, and none of a way of a union or of a pattern', () => {
    expect(broken({}, { a: 6, b: 2, e: 'y' })).toEqual({ '/a': 'At most 5.' });
    expect(broken({}, { d: 0 })).toEqual({ '/d': 'More than 0.' });
  });

  it('counts characters and not code units, and leaves a value the edit did not change', () => {
    expect(broken({ a: 9 }, { a: 9, c: '\u{1F600}' })).toEqual({});
    expect(broken({ a: 9 }, { a: 9, c: 'ab' })).toEqual({ '/c': 'At most 1 character.' });
  });

  it('marks no row that reads as a stored one, wherever the removal of a row above it left it', () => {
    const rows = {
      $ref: '#/definitions/n1',
      definitions: {
        n1: {
          type: 'object',
          properties: {
            l: {
              type: 'array',
              items: { type: 'object', properties: { word: { type: 'string', maxLength: 2 } } },
            },
          },
        },
      },
    };
    const of = (before: unknown, after: unknown) =>
      brokenLimits(rows, jsonToValue(before), jsonToValue(after));
    expect(of({ l: [{ word: 'ok' }, { word: 'long' }] }, { l: [{ word: 'long' }] })).toEqual({});
    expect(of({ l: [{ word: 'ok' }, { word: 'long' }] }, { l: [{ word: 'longer' }] })).toEqual({
      '/l/0/word': 'At most 2 characters.',
    });
  });
});
