import type { Schema, Value } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import { pointerOf, readParameters, type ParameterIssue } from './parameters';

function input(schema: Schema, draft: Record<string, unknown>, revision?: string): Value {
  const result = readParameters(schema, draft as never, revision);
  if ('issues' in result) {
    throw new Error(`unexpected issues: ${JSON.stringify(result.issues)}`);
  }

  return result.input;
}

function issues(schema: Schema, draft: Record<string, unknown>, revision?: string): ParameterIssue[] {
  const result = readParameters(schema, draft as never, revision);
  if ('input' in result) {
    throw new Error(`unexpected input: ${JSON.stringify(result.input)}`);
  }

  return [...result.issues];
}

it('reads a typed number exactly: signed, unsigned and floating point, by the text and not by a JavaScript number', () => {
  const schema: Schema = { type: 'object', additionalProperties: false, properties: {
    low: { type: 'integer' }, high: { type: 'integer' }, big: { type: 'integer' }, ratio: { type: 'number' }, negativeZero: { type: 'number' }, plain: { type: 'number' },
  } };
  expect(input(schema, {
    low: '-9223372036854775808', high: '18446744073709551615', big: '1e24', ratio: ' 0.5 ', negativeZero: '-0', plain: '7',
  })).toEqual({ kind: 'map', value: {
    low: { kind: 'int64', value: '-9223372036854775808' },
    high: { kind: 'uint64', value: '18446744073709551615' },
    big: { kind: 'double', value: 1e24 },
    ratio: { kind: 'double', value: 0.5 },
    negativeZero: { kind: 'double', value: -0 },
    plain: { kind: 'int64', value: '7' },
  } });
});

it('says why a number cannot be sent, at the pointer of its field', () => {
  const schema: Schema = { type: 'object', additionalProperties: false, properties: {
    count: { type: 'integer', minimum: '2', maximum: '4' }, ratio: { type: 'number' }, wide: { type: 'integer' }, huge: { type: 'number' },
  } };
  const found = issues(schema, { count: '1', ratio: 'abc', wide: '18446744073709551616', huge: '1e309' });
  expect(found.map(({ path, code }) => [pointerOf(path), code])).toEqual([
    ['/count', 'minimum'], ['/ratio', 'number'], ['/wide', 'integer-range'], ['/huge', 'finite'],
  ]);
  expect(issues(schema, { count: '5', ratio: '1', wide: '1', huge: '1' })).toEqual([{ path: ['count'], code: 'maximum', limit: '4' }]);
});

it('sends an empty list for a required list nobody added to, and an empty object for a required object nobody started', () => {
  const schema: Schema = { type: 'object', additionalProperties: false, required: ['list', 'group', 'closed'], properties: {
    list: { type: 'array', items: { type: 'string' } },
    group: { type: 'object', properties: { verbose: { type: 'boolean' } } },
    closed: { type: 'object', additionalProperties: false },
    other: { type: 'array', items: { type: 'string' } },
  } };
  expect(input(schema, {})).toEqual({ kind: 'map', value: {
    list: { kind: 'list', value: [] }, group: { kind: 'map', value: {} }, closed: { kind: 'map', value: {} },
  } });
});

it('asks for what a required object of an untouched form still owes, at the field that owes it', () => {
  const schema: Schema = { type: 'object', required: ['bounds'], properties: {
    bounds: { type: 'object', required: ['low'], properties: { low: { type: 'integer' } } },
  } };
  expect(issues(schema, {})).toEqual([{ path: ['bounds', 'low'], code: 'required' }]);
  expect(input(schema, { bounds: { low: '3' } })).toEqual({ kind: 'map', value: { bounds: { kind: 'map', value: { low: { kind: 'int64', value: '3' } } } } });
});

it('refuses a required name the schema does not describe: the form cannot enter it', () => {
  const open: Schema = { type: 'object', required: ['unconstrained'], properties: { declared: { type: 'string' } } };
  expect(issues(open, { declared: 'x' })).toEqual([{ path: ['unconstrained'], code: 'undeclared' }]);
  const closed: Schema = { ...open, additionalProperties: false };
  expect(issues(closed, {})).toEqual([{ path: ['unconstrained'], code: 'closed' }]);
});

it('sends the bound revision and never what the draft holds under its name', () => {
  const schema: Schema = { type: 'object', additionalProperties: false, required: ['expectedSourceRevision', 'options'], properties: {
    expectedSourceRevision: { type: 'string', minLength: '1' },
    options: { type: 'object', additionalProperties: false, required: ['expectedSourceRevision'], properties: { expectedSourceRevision: { type: 'string' } } },
  } };
  expect(input(schema, { expectedSourceRevision: 'forged', options: { expectedSourceRevision: 'typed' } }, '  opaque/007  ')).toEqual({ kind: 'map', value: {
    expectedSourceRevision: { kind: 'string', value: '  opaque/007  ' },
    options: { kind: 'map', value: { expectedSourceRevision: { kind: 'string', value: 'typed' } } },
  } });
  // Without the binding the field is an ordinary one.
  expect(input(schema, { expectedSourceRevision: 'typed', options: { expectedSourceRevision: 'x' } })).toMatchObject({ value: { expectedSourceRevision: { value: 'typed' } } });
});

it('checks a text the way the action does: the choices, valid Unicode and the length in characters', () => {
  const schema: Schema = { type: 'object', additionalProperties: false, properties: {
    mode: { type: 'string', enum: ['', 'fast'] }, note: { type: 'string', minLength: '2' },
  } };
  expect(issues(schema, { mode: 'slow', note: '🧩' }).map(({ path, code }) => [pointerOf(path), code])).toEqual([['/mode', 'enum'], ['/note', 'min-length']]);
  expect(issues(schema, { note: 'a\ud800' }).map(({ code }) => code)).toEqual(['unicode']);
  expect(input(schema, { mode: '', note: '🧩a' })).toEqual({ kind: 'map', value: { mode: { kind: 'string', value: '' }, note: { kind: 'string', value: '🧩a' } } });
});

it('refuses a value of another type than the schema says, and keeps the order of lists', () => {
  const schema: Schema = { type: 'object', additionalProperties: false, properties: {
    flag: { type: 'boolean' }, items: { type: 'array', items: { type: 'integer' } },
  } };
  expect(issues(schema, { flag: 'true' })).toEqual([{ path: ['flag'], code: 'type' }]);
  expect(input(schema, { flag: false, items: ['42', '7'] })).toEqual({ kind: 'map', value: {
    flag: { kind: 'bool', value: false }, items: { kind: 'list', value: [{ kind: 'int64', value: '42' }, { kind: 'int64', value: '7' }] },
  } });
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
  expect(Object.getOwnPropertyDescriptor(result.value, '__proto__')?.value).toEqual({ kind: 'string', value: 'kept' });
});

it('writes the pointer of a path with its escapes', () => {
  expect(pointerOf([])).toBe('');
  expect(pointerOf(['a/b', 'c~d', 2])).toBe('/a~1b/c~0d/2');
});
