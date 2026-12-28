import { describe, expect, it } from 'vitest';
import type { Value } from './domain';
import {
  exactAt,
  exactBody,
  jsonToValue,
  valueToJSON,
  valueToJSONText,
  type PlainBody,
} from './value';

describe('exact resource integer conversions', () => {
  it.each([
    ['-9223372036854775808', 'int64'],
    ['9223372036854775807', 'int64'],
    ['9223372036854775808', 'uint64'],
    ['18446744073709551615', 'uint64'],
  ] as const)('preserves boundary %s without a JS number', (decimal, kind) => {
    const value: Value = { kind, value: decimal };
    expect(valueToJSON(value)).toBe(BigInt(decimal));
    expect(valueToJSONText(value)).toBe(decimal);
    expect(jsonToValue(BigInt(decimal))).toEqual(value);
  });

  it.each(['-9223372036854775809', '18446744073709551616'])(
    'rejects integer outside the domain: %s',
    (decimal) => {
      expect(() => jsonToValue(BigInt(decimal))).toThrow(RangeError);
    },
  );

  it('does not infer integers from quoted decimal strings', () => {
    const decimal = '18446744073709551615';
    expect(jsonToValue(decimal)).toEqual({ kind: 'string', value: decimal });
  });

  it('accepts safe integer numbers and rejects numbers already subject to precision loss', () => {
    expect(jsonToValue(Number.MAX_SAFE_INTEGER)).toEqual({
      kind: 'int64',
      value: '9007199254740991',
    });
    expect(jsonToValue(Number.MIN_SAFE_INTEGER)).toEqual({
      kind: 'int64',
      value: '-9007199254740991',
    });
    expect(() => jsonToValue(Number.MAX_SAFE_INTEGER + 1)).toThrow(RangeError);
    expect(() => jsonToValue(Number.MIN_SAFE_INTEGER - 1)).toThrow(RangeError);
  });

  it('projects unsigned zero exactly without changing the canonical kind', () => {
    const value: Value = { kind: 'uint64', value: '0' };
    expect(valueToJSON(value)).toBe(0);
    expect(valueToJSONText(value)).toBe('0');
  });

  it.each([
    ['-9007199254740991', 'int64', -9007199254740991],
    ['9007199254740991', 'int64', 9007199254740991],
    ['7', 'uint64', 7],
    ['-9007199254740992', 'int64', -9007199254740992n],
    ['9007199254740992', 'uint64', 9007199254740992n],
  ] as const)('projects only exactly safe integer %s', (decimal, kind, expected) => {
    const value: Value = { kind, value: decimal };
    expect(valueToJSON(value)).toBe(expected);
    expect(value).toEqual({ kind, value: decimal });
  });
});

describe('resource floating-point and timestamp presentation', () => {
  it.each([-0, 0, 1, -7, 1.25, 1e20, 1e-20, Number.MIN_VALUE, Number.MAX_VALUE])(
    'preserves double intent for %s in editor text',
    (number) => {
      const value: Value = { kind: 'double', value: number };
      const text = valueToJSONText(value);
      expect(text).toMatch(/[.e]/);
      expect(Object.is(Number(text), number)).toBe(true);
      expect(Object.is(valueToJSON(value), number)).toBe(true);
      if (Object.is(number, -0)) {
        expect(text).toBe('-0.0');
        expect(jsonToValue(number)).toEqual(value);
      }
    },
  );

  it.each([NaN, Infinity, -Infinity])('rejects non-finite double %s', (number) => {
    expect(() => jsonToValue(number)).toThrow(TypeError);
    expect(() => valueToJSONText({ kind: 'double', value: number })).toThrow(TypeError);
  });

  it.each(['1969-12-31T23:59:59.123456789Z', '1900-01-01T00:00:00.000000001Z'])(
    'does not round pre-epoch nanoseconds in %s',
    (timestamp) => {
      const value: Value = { kind: 'timestamp', value: timestamp };
      expect(valueToJSON(value)).toBe(timestamp);
      expect(valueToJSONText(value)).toBe(JSON.stringify(timestamp));
    },
  );
});

describe('resource containers and arbitrary map keys', () => {
  it('preserves mixed nested values and exact integers', () => {
    const value: Value = {
      kind: 'map',
      value: {
        items: {
          kind: 'list',
          value: [
            { kind: 'null' },
            { kind: 'bool', value: false },
            { kind: 'string', value: '' },
            { kind: 'int64', value: '-9223372036854775808' },
            { kind: 'uint64', value: '18446744073709551615' },
            { kind: 'double', value: -0 },
            { kind: 'map', value: { '雪/🌍': { kind: 'string', value: 'line\n\t"\\' } } },
          ],
        },
      },
    };
    expect(valueToJSON(value)).toEqual({
      items: [
        null,
        false,
        '',
        -9223372036854775808n,
        18446744073709551615n,
        -0,
        { '雪/🌍': 'line\n\t"\\' },
      ],
    });
    expect(valueToJSONText(value)).toBe(
      '{"items":[null,false,"",-9223372036854775808,18446744073709551615,-0.0,{"雪/🌍":"line\\n\\t\\"\\\\"}]}',
    );
  });

  it('produces null without a payload and retains empty containers', () => {
    const value = jsonToValue(null);
    expect(value).toEqual({ kind: 'null' });
    expect(Object.prototype.hasOwnProperty.call(value, 'value')).toBe(false);
    expect(valueToJSON(value)).toBeNull();
    expect(valueToJSONText(value)).toBe('null');
    expect(valueToJSONText(jsonToValue([{}, []]))).toBe('[{},[]]');
  });

  it('keeps prototype-like names as own data properties without polluting prototypes', () => {
    const text =
      '{"__proto__":{"p45Polluted":true},"constructor":"literal","prototype":null,"":"empty key","雪/🌍":"unicode","a\\u0000b":"nul key"}';
    const native = JSON.parse(text) as { [key: string]: unknown };
    const authored = jsonToValue(native);
    const plain = valueToJSON(authored) as { [key: string]: unknown };
    expect(plain).toEqual(native);
    expect(Object.getPrototypeOf(plain)).toBe(Object.prototype);
    expect(Object.prototype.hasOwnProperty.call(plain, '__proto__')).toBe(true);
    expect(Object.getOwnPropertyDescriptor(plain, '__proto__')).toMatchObject({
      value: { p45Polluted: true },
      enumerable: true,
      writable: true,
    });
    expect(plain.constructor).toBe('literal');
    expect(Object.prototype).not.toHaveProperty('p45Polluted');
    expect(Object.getPrototypeOf({})).toBe(Object.prototype);
    expect(JSON.parse(valueToJSONText(authored))).toEqual(native);
  });
});

describe('authored text', () => {
  it.each(['\ud800', '\udc00', '\ud800x', 'x\udc00'])(
    'rejects unpaired Unicode in authored strings and keys',
    (text) => {
      expect(() => jsonToValue(text)).toThrow(TypeError);
      expect(() => jsonToValue(Object.fromEntries([[text, null]]))).toThrow(TypeError);
    },
  );

  it('accepts supplementary code points', () => {
    expect(jsonToValue('😀雪')).toEqual({ kind: 'string', value: '😀雪' });
  });
});

/** A record's body as the host writes it: the cases of `TestAPlainRecordIsItsJSONAndTheKindsThatJSONDoesNotSay` (`backend/pkg/viewdata/plain_test.go`). */
const told = (body: string, kinds = ''): PlainBody =>
  JSON.parse(
    kinds === '' ? `{"body":${body}}` : `{"body":${body},"bodyKinds":${kinds}}`,
  ) as PlainBody;

describe('the exact body of a record', () => {
  it.each<[string, string, Value]>([
    ['null', '', { kind: 'null' }],
    ['true', '', { kind: 'bool', value: true }],
    ['"7"', '', { kind: 'string', value: '7' }],
    ['-7', '', { kind: 'int64', value: '-7' }],
    ['9007199254740991', '', { kind: 'int64', value: '9007199254740991' }],
    ['"9007199254740992"', '"int64"', { kind: 'int64', value: '9007199254740992' }],
    ['"-9223372036854775808"', '"int64"', { kind: 'int64', value: '-9223372036854775808' }],
    ['7', '"uint64"', { kind: 'uint64', value: '7' }],
    ['"18446744073709551615"', '"uint64"', { kind: 'uint64', value: '18446744073709551615' }],
    ['1.25', '', { kind: 'double', value: 1.25 }],
    ['5e-324', '', { kind: 'double', value: 5e-324 }],
    ['3', '"double"', { kind: 'double', value: 3 }],
    ['1e+300', '"double"', { kind: 'double', value: 1e300 }],
    ['-0', '"double"', { kind: 'double', value: -0 }],
    [
      '"2026-12-23T01:02:03.000000004Z"',
      '"timestamp"',
      { kind: 'timestamp', value: '2026-12-23T01:02:03.000000004Z' },
    ],
    ['[]', '', { kind: 'list', value: [] }],
    ['{}', '', { kind: 'map', value: {} }],
    [
      '{"":1,"a/b~":{"deep":0},"list":[1,2,null,"2026-12-23T01:02:03Z"],"name":"web","spec":{"replicas":3}}',
      '{"":"uint64","a/b~":{"deep":"double"},"list":{"1":"uint64","3":"timestamp"}}',
      {
        kind: 'map',
        value: {
          '': { kind: 'uint64', value: '1' },
          'a/b~': { kind: 'map', value: { deep: { kind: 'double', value: 0 } } },
          list: {
            kind: 'list',
            value: [
              { kind: 'int64', value: '1' },
              { kind: 'uint64', value: '2' },
              { kind: 'null' },
              { kind: 'timestamp', value: '2026-12-23T01:02:03Z' },
            ],
          },
          name: { kind: 'string', value: 'web' },
          spec: { kind: 'map', value: { replicas: { kind: 'int64', value: '3' } } },
        },
      },
    ],
  ])('reads %s with the kinds %s', (body, kinds, value) => {
    expect(exactBody(told(body, kinds))).toStrictEqual(value);
    expect(exactAt(told(body, kinds), [])).toStrictEqual(value);
  });

  it('reads one value of a body, and nothing where the body has none', () => {
    const record = told(
      '{"list":[1],"name":"web","spec":{"size":2}}',
      '{"spec":{"size":"uint64"}}',
    );
    expect(exactAt(record, ['spec', 'size'])).toEqual({ kind: 'uint64', value: '2' });
    expect(exactAt(record, ['name'])).toEqual({ kind: 'string', value: 'web' });
    for (const path of [
      ['list', '0'],
      ['list', 'length'],
      ['spec', 'size', '0'],
      ['name', '0'],
      ['name', 'length'],
      ['constructor'],
      ['toString'],
    ])
      expect(exactAt(record, path)).toBeUndefined();
  });

  it('gives the same object for the same body, and another when its kinds changed', () => {
    const { body } = told('{"size":7}');
    const first = exactBody({ body });
    expect(exactBody({ body })).toBe(first);
    expect(exactBody({ body, bodyKinds: { size: 'uint64' } })).toEqual({
      kind: 'map',
      value: { size: { kind: 'uint64', value: '7' } },
    });
  });
});
