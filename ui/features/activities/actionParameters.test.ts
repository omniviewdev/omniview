import { describe, expect, it } from 'vitest';
import { jsonTextToValue, type Schema } from '@omniviewdev/runtime';
import { actionParameterValue, createActionParameterDraft } from './actionParameters';

describe('reviewed action parameters', () => {
  it('keeps uint64 input exact through scalar and JSON array fields', () => {
    const schema: Schema = {
      type: 'object',
      properties: { capacity: { type: 'integer' }, snapshots: { type: 'array' } },
      required: ['capacity'],
    };
    const input = jsonTextToValue(
      '{"capacity":18446744073709551615,"snapshots":[9007199254740993]}',
    );
    const draft = createActionParameterDraft(schema, input);
    expect(actionParameterValue(schema, draft)).toEqual(input);
    draft.fields.capacity.text = '18446744073709551616';
    expect(() => actionParameterValue(schema, draft)).toThrow(/range/);
  });

  it('compares integer bounds without rounding adjacent values through number', () => {
    const schema: Schema = {
      type: 'object',
      properties: { capacity: { type: 'integer', minimum: '9007199254740993' } },
      required: ['capacity'],
    };
    const draft = createActionParameterDraft(
      schema,
      jsonTextToValue('{"capacity":9007199254740993}'),
    );
    expect(actionParameterValue(schema, draft)).toEqual(
      jsonTextToValue('{"capacity":9007199254740993}'),
    );
    draft.fields.capacity.text = '9007199254740992';
    expect(() => actionParameterValue(schema, draft)).toThrow(/at least/);
  });

  it('distinguishes omitted optional input from explicit false and empty text', () => {
    const schema: Schema = {
      type: 'object',
      properties: { verify: { type: 'boolean' }, note: { type: 'string' } },
    };
    const draft = createActionParameterDraft(schema, jsonTextToValue('{}'));
    expect(actionParameterValue(schema, draft)).toEqual(jsonTextToValue('{}'));
    draft.fields.verify.enabled = true;
    draft.fields.note.enabled = true;
    expect(actionParameterValue(schema, draft)).toEqual(
      jsonTextToValue('{"verify":false,"note":""}'),
    );
  });

  it('preserves visible unconstrained values and checks nested required and enum constraints', () => {
    const schema: Schema = {
      type: 'object',
      properties: {
        policy: {
          type: 'object',
          properties: { mode: { type: 'string', enum: ['safe', 'fast'] } },
          required: ['mode'],
        },
      },
      required: ['policy'],
    };
    const input = jsonTextToValue(
      '{"policy":{"mode":"safe","opaque":9007199254740993},"providerFlag":true}',
    );
    const draft = createActionParameterDraft(schema, input);
    expect(actionParameterValue(schema, draft)).toEqual(input);
    draft.fields.policy.text = '{"mode":"unsafe"}';
    expect(() => actionParameterValue(schema, draft)).toThrow(/available choices/);
    draft.fields.policy.text = '{}';
    expect(() => actionParameterValue(schema, draft)).toThrow(/mode is required/);
  });

  it('checks typed array items, Unicode length, and closed objects at every depth', () => {
    const schema: Schema = {
      type: 'object',
      additionalProperties: false,
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: { note: { type: 'string', minLength: '2' } },
            required: ['note'],
            additionalProperties: false,
          },
        },
      },
    };
    const input = jsonTextToValue('{"items":[{"note":"🌊x"}]}');
    const draft = createActionParameterDraft(schema, input);
    expect(actionParameterValue(schema, draft)).toEqual(input);

    draft.fields.items.text = '[{"note":"🌊"}]';
    expect(() => actionParameterValue(schema, draft)).toThrow(/items\[0\]\.note must contain at least 2/);
    draft.fields.items.text = '[{"note":"ab","extra":true}]';
    expect(() => actionParameterValue(schema, draft)).toThrow(/items\[0\]\.extra is not allowed/);
    draft.fields.items.text = '[{"note":"ab"}]';
    draft.additional = '{"extra":true}';
    expect(() => actionParameterValue(schema, draft)).toThrow(/Parameters\.extra is not allowed/);
  });

  it('compares a tagged double with the exact decimal bound, not its printed form', () => {
    const schema: Schema = {
      type: 'object',
      properties: { ratio: { type: 'number', maximum: '1e-1' } },
    };
    const draft = createActionParameterDraft(schema, jsonTextToValue('{"ratio":0.1}'));
    expect(() => actionParameterValue(schema, draft)).toThrow(/must not exceed/);
    draft.fields.ratio.text = '0.09999999999999999';
    expect(actionParameterValue(schema, draft)).toEqual(jsonTextToValue('{"ratio":0.09999999999999999}'));
  });

  it('rejects hidden duplicate fields in additional parameters', () => {
    const schema: Schema = { type: 'object', properties: { replicas: { type: 'integer' } } };
    const draft = createActionParameterDraft(schema, jsonTextToValue('{"replicas":3}'));
    draft.additional = '{"replicas":9}';
    expect(() => actionParameterValue(schema, draft)).toThrow(/own field/);
  });
});
