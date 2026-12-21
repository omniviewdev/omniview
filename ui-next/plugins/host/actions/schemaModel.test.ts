import { SCHEMA_FORM_BUDGETS, type SchemaFormField } from '@omniviewdev/kit';
import type { Schema, SchemaProperty } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import { schemaAdditional, schemaFields } from './schemaModel';

const NUMBER_HELP = 'Use a decimal point or exponent for a floating-point value.';

it.each<[string, SchemaProperty, Partial<SchemaFormField>]>([
  // A text without choices is several lines: a pasted argument keeps its line breaks.
  ['a string', { type: 'string' }, { types: ['string'], format: 'multiline' }],
  ['a described string', { type: 'string', description: 'Why.' }, { types: ['string'], description: 'Why.', format: 'multiline' }],
  ['a string with choices', { type: 'string', enum: ['', 'fast'] }, { types: ['string'], enum: ['', 'fast'] }],
  ['a string with a minimum length', { type: 'string', minLength: '3' }, { types: ['string'], format: 'multiline' }],
  // A number is typed as text: the draft of the form holds JavaScript numbers, and an action number is read exactly (signed and unsigned 64-bit, decimal bounds).
  ['an integer', { type: 'integer', minimum: '1', maximum: '9' }, { types: ['string'] }],
  ['a number', { type: 'number' }, { types: ['string'], description: NUMBER_HELP }],
  ['a described number', { type: 'number', description: 'A ratio.' }, { types: ['string'], description: 'A ratio.' }],
  ['a boolean', { type: 'boolean' }, { types: ['boolean'] }],
])('maps %s', (_, property, expected) => {
  const schema: Schema = { type: 'object', additionalProperties: false, properties: { field: property } };
  expect(schemaFields(schema, false)).toEqual([{ name: 'field', ...expected }]);
});

it('marks a required scalar required, and no field read-only or write-only', () => {
  const schema: Schema = {
    type: 'object', required: ['a'], properties: { a: { type: 'string' }, b: { type: 'string' } },
  };
  const [a, b] = schemaFields(schema, false);
  expect(a).toMatchObject({ name: 'a', required: true });
  expect(b?.required).not.toBe(true);
  for (const field of [a, b]) {
    expect(field?.readOnly).not.toBe(true);
    expect(field?.writeOnly).not.toBe(true);
  }
});

it('keeps the order of the properties, then the required names the schema does not describe', () => {
  const schema: Schema = {
    type: 'object', required: ['late', 'second'], properties: { first: { type: 'string' }, second: { type: 'string' } },
  };
  expect(schemaFields(schema, false).map((field) => field.name)).toEqual(['first', 'second', 'late']);
  // It has no type, so the form takes any JSON value; the host never invents a type.
  expect(schemaFields(schema, false).at(-1)).toEqual({ name: 'late', required: true });
});

it('maps an object to a group and an array to a list, and leaves required to the reader of the draft', () => {
  const schema: Schema = {
    type: 'object', required: ['group', 'list'], properties: {
      group: { type: 'object', description: 'Inner.', required: ['x'], properties: { x: { type: 'integer' }, y: { type: 'boolean' } } },
      list: { type: 'array', items: { type: 'string', description: 'One.' } },
    },
  };
  // A required object or list is always sent (empty when untouched), so the form must not hold the submit back for it.
  expect(schemaFields(schema, false)).toEqual([
    {
      name: 'group', types: ['object'], description: 'Inner.', additional: {},
      children: [{ name: 'x', types: ['string'], required: true }, { name: 'y', types: ['boolean'] }],
    },
    { name: 'list', types: ['array'], items: { label: 'Item', types: ['string'], description: 'One.', format: 'multiline' } },
  ]);
});

it('takes members by name in an open object, and any JSON value where the schema gives no type', () => {
  const schema: Schema = {
    type: 'object', properties: {
      open: { type: 'object' },
      closed: { type: 'object', additionalProperties: false },
      loose: { type: 'array' },
    },
  };
  expect(schemaFields(schema, false)).toEqual([
    { name: 'open', types: ['object'], children: [], additional: {} },
    { name: 'closed', types: ['object'], children: [] },
    { name: 'loose', types: ['array'], items: { label: 'Item' } },
  ]);
  expect(schemaAdditional(schema)).toEqual({});
  expect(schemaAdditional({ ...schema, additionalProperties: false })).toBeUndefined();
});

it('draws the bound source revision of the top level as read-only, and no nested field of that name', () => {
  const revision: SchemaProperty = { type: 'string', minLength: '1' };
  const schema: Schema = {
    type: 'object', required: ['expectedSourceRevision', 'options'], properties: {
      expectedSourceRevision: revision,
      options: { type: 'object', required: ['expectedSourceRevision'], properties: { expectedSourceRevision: revision } },
    },
  };
  const [bound, options] = schemaFields(schema, true);
  expect(bound).toMatchObject({ name: 'expectedSourceRevision', readOnly: true });
  expect(options?.children?.[0]?.readOnly).not.toBe(true);
  expect(schemaFields(schema, false)[0]?.readOnly).not.toBe(true);
});

it('stops below the depth the form accepts, and says nothing more of what is deeper', () => {
  let property: SchemaProperty = { type: 'string' };
  for (let level = 0; level < SCHEMA_FORM_BUDGETS.depth + 8; level += 1) {
    property = { type: 'object', additionalProperties: false, properties: { node: property } };
  }

  let depth = 0;
  for (let fields: readonly SchemaFormField[] | undefined = schemaFields({ type: 'object', properties: { node: property } }, false); fields?.[0] !== undefined; fields = fields[0].children) {
    depth += 1;
  }

  expect(depth).toBeLessThanOrEqual(SCHEMA_FORM_BUDGETS.depth + 1);
});

it('reads a property named __proto__ as a field like any other', () => {
  const properties: Record<string, SchemaProperty> = {};
  Object.defineProperty(properties, '__proto__', { value: { type: 'string' }, enumerable: true });
  const [field] = schemaFields({ type: 'object', properties }, false);
  expect(field).toEqual({ name: '__proto__', types: ['string'], format: 'multiline' });
});
