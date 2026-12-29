import { SCHEMA_FORM_BUDGETS, type SchemaFormField } from '@omniviewdev/kit';
import type { Schema, SchemaProperty } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import { schemaAdditional, schemaFields } from './schemaModel';

const NUMBER_HELP = 'Use a decimal point or exponent for a floating-point value.';

it.each<[string, SchemaProperty, Partial<SchemaFormField>]>([
  // A parameter's text is one line, in which Enter is the form's; a pasted line break is kept. The text of a list's item, an argument, may be several lines.
  ['a string', { type: 'string' }, { types: ['string'], format: 'line' }],
  [
    'a described string',
    { type: 'string', description: 'Why.' },
    { types: ['string'], description: 'Why.', format: 'line' },
  ],
  [
    'a string with choices',
    { type: 'string', enum: ['', 'fast'] },
    { types: ['string'], enum: ['', 'fast'] },
  ],
  [
    'a string with a minimum length',
    { type: 'string', minLength: '3' },
    { types: ['string'], format: 'line' },
  ],
  // A number is typed as text: the draft of the form holds JavaScript numbers, and an action number is read exactly (signed and unsigned 64-bit, decimal bounds).
  [
    'an integer',
    { type: 'integer', minimum: '1', maximum: '9' },
    { types: ['string'], format: 'integer', minimum: 1, maximum: 9 },
  ],
  // A bound a number would round is the run's own to check: no stepper claims it.
  [
    'an unsigned integer',
    { type: 'integer', maximum: '18446744073709551615' },
    { types: ['string'], format: 'integer' },
  ],
  ['a number', { type: 'number' }, { types: ['string'], description: NUMBER_HELP }],
  [
    'a described number',
    { type: 'number', description: 'A ratio.' },
    { types: ['string'], description: 'A ratio.' },
  ],
  ['a boolean', { type: 'boolean' }, { types: ['boolean'] }],
])('maps %s', (_, property, expected) => {
  const schema: Schema = {
    type: 'object',
    additionalProperties: false,
    properties: { field: property },
  };
  expect(schemaFields(schema, false)).toEqual([{ name: 'field', label: 'Field', ...expected }]);
});

it('marks a required scalar required, and no field read-only or write-only', () => {
  const schema: Schema = {
    type: 'object',
    required: ['a'],
    properties: { a: { type: 'string' }, b: { type: 'string' } },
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
    type: 'object',
    required: ['late'],
    properties: { first: { type: 'string' }, second: { type: 'string' } },
  };
  expect(schemaFields(schema, false).map((field) => field.name)).toEqual([
    'first',
    'second',
    'late',
  ]);
  // It has no type, so the form takes any JSON value; the host never invents a type.
  expect(schemaFields(schema, false).at(-1)).toEqual({
    name: 'late',
    label: 'Late',
    required: true,
  });
});

it('maps an object to a group and an array to a list, and leaves required to the reader of the draft', () => {
  const schema: Schema = {
    type: 'object',
    required: ['group', 'list'],
    properties: {
      group: {
        type: 'object',
        description: 'Inner.',
        required: ['x'],
        properties: { x: { type: 'integer' }, y: { type: 'boolean' } },
      },
      list: { type: 'array', items: { type: 'string', description: 'One.' } },
    },
  };
  // A required object or list is always sent (empty when untouched), so the form must not hold the submit back for it.
  expect(schemaFields(schema, false)).toEqual([
    {
      name: 'group',
      label: 'Group',
      types: ['object'],
      description: 'Inner.',
      additional: {},
      children: [
        { name: 'x', label: 'X', types: ['string'], format: 'integer', required: true },
        { name: 'y', label: 'Y', types: ['boolean'] },
      ],
    },
    {
      name: 'list',
      label: 'List',
      types: ['array'],
      items: { label: 'Item', types: ['string'], description: 'One.', format: 'multiline' },
    },
  ]);
});

it('takes members by name in an open object, and any JSON value where the schema gives no type', () => {
  const schema: Schema = {
    type: 'object',
    properties: {
      open: { type: 'object' },
      closed: { type: 'object', additionalProperties: false },
      loose: { type: 'array' },
    },
  };
  expect(schemaFields(schema, false)).toEqual([
    { name: 'open', label: 'Open', types: ['object'], children: [], additional: {} },
    { name: 'closed', label: 'Closed', types: ['object'], children: [] },
    { name: 'loose', label: 'Loose', types: ['array'], items: { label: 'Item' } },
  ]);
  expect(schemaAdditional(schema)).toEqual({});
  expect(schemaAdditional({ ...schema, additionalProperties: false })).toBeUndefined();
});

it('draws the bound source revision of the top level as read-only, and no nested field of that name', () => {
  const revision: SchemaProperty = { type: 'string', minLength: '1' };
  const schema: Schema = {
    type: 'object',
    required: ['expectedSourceRevision', 'options'],
    properties: {
      expectedSourceRevision: revision,
      options: {
        type: 'object',
        required: ['expectedSourceRevision'],
        properties: { expectedSourceRevision: revision },
      },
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
  for (
    let fields: readonly SchemaFormField[] | undefined = schemaFields(
      { type: 'object', properties: { node: property } },
      false,
    );
    fields?.[0] !== undefined;
    fields = fields[0].children
  ) {
    depth += 1;
  }

  expect(depth).toBeLessThanOrEqual(SCHEMA_FORM_BUDGETS.depth + 1);
});

it('reads a property named __proto__ as a field like any other', () => {
  const properties: Record<string, SchemaProperty> = {};
  Object.defineProperty(properties, '__proto__', { value: { type: 'string' }, enumerable: true });
  const [field] = schemaFields({ type: 'object', properties }, false);
  expect(field).toEqual({
    name: '__proto__',
    label: '__proto__',
    types: ['string'],
    format: 'line',
  });
});

it('says a key as words, and leaves a key that is not one word of code as it is', () => {
  const properties = Object.fromEntries(
    [
      'gracePeriodSeconds',
      'set_values',
      'dryRun',
      'useHTTPProxy',
      'CPU',
      'app.example/note',
      'two words',
    ].map((key) => [key, { type: 'string' } as const]),
  );
  expect(schemaFields({ type: 'object', properties }, false).map((field) => field.label)).toEqual([
    'Grace period seconds',
    'Set values',
    'Dry run',
    'Use HTTP proxy',
    'CPU',
    'app.example/note',
    'two words',
  ]);
});

const labelled = (...keys: string[]) =>
  schemaFields(
    {
      type: 'object',
      properties: Object.fromEntries(keys.map((key) => [key, { type: 'string' } as const])),
    },
    false,
  ).map((field) => field.label);

it('keeps an initialism in the plural whole, and a version of the protocol', () => {
  expect(labelled('maxURLs', 'clusterIPs', 'subnetCIDRs', 'IPv4', 'ipv6Address')).toEqual([
    'Max URLs',
    'Cluster IPs',
    'Subnet CIDRs',
    'IPv4',
    'Ipv6 address',
  ]);
});

it('says a key as it is written where two keys would read alike', () => {
  expect(labelled('fooBar', 'foo_bar', 'FooBar', 'other')).toEqual([
    'fooBar',
    'foo_bar',
    'FooBar',
    'Other',
  ]);
});

it('keeps a version in a word whole', () => {
  expect(labelled('W3cVersion', 'v1beta1Field', 'targetS3Bucket', 'sha256Sum')).toEqual([
    'W3c version',
    'V1beta1 field',
    'Target S3 bucket',
    'Sha256 sum',
  ]);
});

it('labels a property with its title and passes a stated default, with a number as its own text', () => {
  const fields = schemaFields(
    {
      type: 'object',
      properties: {
        gracePeriodSeconds: { type: 'integer', title: 'Grace period', default: '30' },
        ratio: { type: 'number', default: '1.0' },
        mode: { type: 'string', default: '"fast"' },
        force: { type: 'boolean', default: 'false' },
        none: { type: 'string' },
      },
    },
    false,
  );
  expect(fields.map(({ label, default: stated }) => [label, stated])).toEqual([
    ['Force', false],
    ['Grace period', '30'],
    ['Ratio', '1.0'],
    ['Mode', 'fast'],
    ['None', undefined],
  ]);
});

it("puts what must be filled in first and the switches next to each other, each group in the schema's order", () => {
  const schema: Schema = {
    type: 'object',
    required: ['name'],
    additionalProperties: false,
    properties: {
      wait: { type: 'integer' },
      force: { type: 'boolean' },
      mode: { type: 'string', enum: ['a'] },
      name: { type: 'string' },
      prune: { type: 'boolean' },
    },
  };
  expect(schemaFields(schema, false).map((field) => field.name)).toEqual([
    'name',
    'force',
    'prune',
    'wait',
    'mode',
  ]);
});
