import type { Schema, Value } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import { pointerOf } from './pointer';
import { readParameters, type ParameterIssue } from './parameters';

function input(schema: Schema, draft: Record<string, unknown>, revision?: string): Value {
  const result = readParameters(schema, draft as never, revision);
  if ('issues' in result) {
    throw new Error(`unexpected issues: ${JSON.stringify(result.issues)}`);
  }

  return result.input;
}

function issues(
  schema: Schema,
  draft: Record<string, unknown>,
  revision?: string,
): ParameterIssue[] {
  const result = readParameters(schema, draft as never, revision);
  if ('input' in result) {
    throw new Error(`unexpected input: ${JSON.stringify(result.input)}`);
  }

  return [...result.issues];
}

it('reads a typed number exactly: signed, unsigned and floating point, by the text and not by a JavaScript number', () => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    properties: {
      low: { type: 'integer' },
      high: { type: 'integer' },
      big: { type: 'integer' },
      ratio: { type: 'number' },
      negativeZero: { type: 'number' },
      plain: { type: 'number' },
    },
  };
  expect(
    input(schema, {
      low: '-9223372036854775808',
      high: '18446744073709551615',
      big: '1000000000000000000',
      ratio: ' 0.5 ',
      negativeZero: '-0',
      plain: '7',
    }),
  ).toEqual({
    kind: 'map',
    value: {
      low: { kind: 'int64', value: '-9223372036854775808' },
      high: { kind: 'uint64', value: '18446744073709551615' },
      big: { kind: 'int64', value: '1000000000000000000' },
      ratio: { kind: 'double', value: 0.5 },
      negativeZero: { kind: 'double', value: -0 },
      plain: { kind: 'int64', value: '7' },
    },
  });
});

it('says why a number cannot be sent, at the pointer of its field', () => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    properties: {
      count: { type: 'integer', minimum: '2', maximum: '4' },
      ratio: { type: 'number' },
      wide: { type: 'integer' },
      huge: { type: 'number' },
    },
  };
  const found = issues(schema, {
    count: '1',
    ratio: 'abc',
    wide: '18446744073709551616',
    huge: '1e309',
  });
  expect(found.map(({ path, code }) => [pointerOf(path), code])).toEqual([
    ['/count', 'minimum'],
    ['/ratio', 'number'],
    ['/wide', 'integer-range'],
    ['/huge', 'finite'],
  ]);
  expect(issues(schema, { count: '5', ratio: '1', wide: '1', huge: '1' })).toEqual([
    { path: ['count'], code: 'maximum', limit: '4' },
  ]);
});

it('refuses a number it cannot send exactly: an integer that is not an integer literal, a decimal a double cannot keep', () => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    properties: { count: { type: 'integer' }, ratio: { type: 'number' } },
  };
  for (const written of ['2e0', '2.0', '1e24']) {
    expect(issues(schema, { count: written })).toEqual([{ path: ['count'], code: 'integer' }]);
  }

  // `1000000000000000100.0` has the shortest decimal of the double it becomes, 1000000000000000128: a whole double past the safe range is refused.
  for (const lossy of [
    '9007199254740993.0',
    '1e-400',
    '0.30000000000000001',
    '9007199254740993e0',
    '1000000000000000100.0',
    '1e300',
  ]) {
    expect(issues(schema, { ratio: lossy })).toEqual([{ path: ['ratio'], code: 'inexact' }]);
  }

  expect(input(schema, { ratio: '1e-300' })).toEqual({
    kind: 'map',
    value: { ratio: { kind: 'double', value: 1e-300 } },
  });
});

it('reads a value the schema gives no type, a free-form member of an open object, and an element of a list that names no type', () => {
  const schema: Schema = {
    type: 'object',
    properties: {
      groups: { type: 'array' },
      values: { type: 'object' },
      closed: { type: 'object', additionalProperties: false, properties: {} },
    },
  };
  expect(
    input(schema, {
      groups: ['', 1, -0, 1.5, '9007199254740993'],
      values: { a: { b: [true, null] }, 'with space': 'y' },
      extra: 2,
      closed: { stray: 1 },
    }),
  ).toEqual({
    kind: 'map',
    value: {
      groups: {
        kind: 'list',
        value: [
          { kind: 'string', value: '' },
          { kind: 'int64', value: '1' },
          { kind: 'double', value: -0 },
          { kind: 'double', value: 1.5 },
          { kind: 'string', value: '9007199254740993' },
        ],
      },
      values: {
        kind: 'map',
        value: {
          a: {
            kind: 'map',
            value: {
              b: { kind: 'list', value: [{ kind: 'bool', value: true }, { kind: 'null' }] },
            },
          },
          'with space': { kind: 'string', value: 'y' },
        },
      },
      closed: { kind: 'map', value: {} },
      extra: { kind: 'int64', value: '2' },
    },
  });
});

it('sends an empty list for a required list nobody added to, and an empty object for a required object nobody started', () => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    required: ['list', 'group', 'closed'],
    properties: {
      list: { type: 'array', items: { type: 'string' } },
      group: { type: 'object', properties: { verbose: { type: 'boolean' } } },
      closed: { type: 'object', additionalProperties: false },
      other: { type: 'array', items: { type: 'string' } },
    },
  };
  expect(input(schema, {})).toEqual({
    kind: 'map',
    value: {
      list: { kind: 'list', value: [] },
      group: { kind: 'map', value: {} },
      closed: { kind: 'map', value: {} },
    },
  });
});

it('asks for what a required object of an untouched form still owes, at the field that owes it', () => {
  const schema: Schema = {
    type: 'object',
    required: ['bounds'],
    properties: {
      bounds: { type: 'object', required: ['low'], properties: { low: { type: 'integer' } } },
    },
  };
  expect(issues(schema, {})).toEqual([{ path: ['bounds', 'low'], code: 'required' }]);
  expect(input(schema, { bounds: { low: '3' } })).toEqual({
    kind: 'map',
    value: { bounds: { kind: 'map', value: { low: { kind: 'int64', value: '3' } } } },
  });
});

it('takes any value for a required name an open schema does not describe, and refuses one a closed schema cannot hold', () => {
  const open: Schema = {
    type: 'object',
    required: ['unconstrained'],
    properties: { declared: { type: 'string' } },
  };
  expect(issues(open, { declared: 'x' })).toEqual([{ path: ['unconstrained'], code: 'required' }]);
  expect(input(open, { unconstrained: [1] })).toEqual({
    kind: 'map',
    value: { unconstrained: { kind: 'list', value: [{ kind: 'int64', value: '1' }] } },
  });
  const closed: Schema = { ...open, additionalProperties: false };
  expect(issues(closed, {})).toEqual([{ path: ['unconstrained'], code: 'closed' }]);
});

it('sends the bound revision and never what the draft holds under its name', () => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    required: ['expectedSourceRevision', 'options'],
    properties: {
      expectedSourceRevision: { type: 'string', minLength: '1' },
      options: {
        type: 'object',
        additionalProperties: false,
        required: ['expectedSourceRevision'],
        properties: { expectedSourceRevision: { type: 'string' } },
      },
    },
  };
  expect(
    input(
      schema,
      { expectedSourceRevision: 'forged', options: { expectedSourceRevision: 'typed' } },
      '  opaque/007  ',
    ),
  ).toEqual({
    kind: 'map',
    value: {
      expectedSourceRevision: { kind: 'string', value: '  opaque/007  ' },
      options: {
        kind: 'map',
        value: { expectedSourceRevision: { kind: 'string', value: 'typed' } },
      },
    },
  });
  // Without the binding the field is an ordinary one.
  expect(
    input(schema, { expectedSourceRevision: 'typed', options: { expectedSourceRevision: 'x' } }),
  ).toMatchObject({ value: { expectedSourceRevision: { value: 'typed' } } });
});

it('checks a text the way the action does: the choices, valid Unicode and the length in characters', () => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    properties: {
      mode: { type: 'string', enum: ['', 'fast'] },
      note: { type: 'string', minLength: '2' },
    },
  };
  expect(
    issues(schema, { mode: 'slow', note: '🧩' }).map(({ path, code }) => [pointerOf(path), code]),
  ).toEqual([
    ['/mode', 'enum'],
    ['/note', 'min-length'],
  ]);
  expect(issues(schema, { note: 'a\ud800' }).map(({ code }) => code)).toEqual(['unicode']);
  expect(input(schema, { mode: '', note: '🧩a' })).toEqual({
    kind: 'map',
    value: { mode: { kind: 'string', value: '' }, note: { kind: 'string', value: '🧩a' } },
  });
});

it('refuses a value of another type than the schema says, and keeps the order of lists', () => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    properties: { flag: { type: 'boolean' }, items: { type: 'array', items: { type: 'integer' } } },
  };
  expect(issues(schema, { flag: 'true' })).toEqual([{ path: ['flag'], code: 'type' }]);
  expect(input(schema, { flag: false, items: ['42', '7'] })).toEqual({
    kind: 'map',
    value: {
      flag: { kind: 'bool', value: false },
      items: {
        kind: 'list',
        value: [
          { kind: 'int64', value: '42' },
          { kind: 'int64', value: '7' },
        ],
      },
    },
  });
  expect(issues(schema, { items: ['1', ''] })).toEqual([{ path: ['items', 1], code: 'required' }]);
});

it('keeps a member named __proto__ as data', () => {
  const properties: Record<string, { type: 'string' }> = {};
  Object.defineProperty(properties, '__proto__', { value: { type: 'string' }, enumerable: true });
  const draft = {};
  Object.defineProperty(draft, '__proto__', { value: 'kept', enumerable: true });
  const result = input({ type: 'object', additionalProperties: false, properties }, draft);
  if (result.kind !== 'map') {
    throw new Error('expected a map');
  }

  expect(Object.getPrototypeOf(result.value)).toBe(Object.prototype);
  expect(Object.keys(result.value)).toEqual(['__proto__']);
  expect(Object.getOwnPropertyDescriptor(result.value, '__proto__')?.value).toEqual({
    kind: 'string',
    value: 'kept',
  });
});

it('writes the pointer of a path with its escapes', () => {
  expect(pointerOf([])).toBe('');
  expect(pointerOf(['a/b', 'c~d', 2])).toBe('/a~1b/c~0d/2');
});
