import { describe, expect, it } from 'vitest';
import type { ActionAvailability, ActionCondition, ResourceRecord, Value } from '@omniviewdev/runtime/ui/v2';
import { actionDisabledReason } from './availability';
import type { ActionTargetV1 } from './types';

const reference = { address: { provider: 'example', authority: 'one', type: 'widget', scope: [], id: 'one' }, incarnation: 'first' };
const target: ActionTargetV1 = { pluginID: 'example', route: { connection: 'one' }, reference };
const record: ResourceRecord = {
  reference,
  representation: { id: 'native', revision: '9' },
  coverage: { kind: 'complete', paths: [] },
  body: { kind: 'map', value: {} },
};
const failure = 'Widget state does not allow this action.';
const availability = (...when: ActionCondition[]): ActionAvailability => ({ representation: 'native', when, reason: failure });

function reason(condition: ActionCondition, body: Readonly<Record<string, Value>> = {}, coverage = record.coverage) {
  return actionDisabledReason(availability(condition), { ...target, record: { ...record, body: { kind: 'map', value: body }, coverage } });
}

describe('action availability evidence', () => {
  it('requires the actual reference, incarnation and representation', () => {
    const rule = availability({ field: ['state'], op: 'absent' });
    expect(actionDisabledReason(undefined, target)).toBeUndefined();
    expect(actionDisabledReason(rule, { ...target, record })).toBeUndefined();
    expect(actionDisabledReason(rule, target)).toMatch(/unavailable/i);
    expect(actionDisabledReason(rule, { ...target, record: { ...record, reference: { ...reference, incarnation: 'second' } } })).toMatch(/unavailable/i);
    expect(actionDisabledReason(rule, { ...target, record: { ...record, representation: { id: 'summary', revision: '9' } } })).toMatch(/unavailable/i);
    expect(actionDisabledReason(rule, { ...target, record: { ...record, reference: { ...reference, address: { ...reference.address, authority: 'two' } } } })).toMatch(/unavailable/i);
  });

  it('uses exact scalar tags and integer strings without numeric coercion', () => {
    const equals: ActionCondition = { field: ['value'], op: 'equals', value: { kind: 'int64', value: '9007199254740993' } };
    expect(reason(equals, { value: equals.value })).toBeUndefined();
    expect(reason(equals, { value: { kind: 'int64', value: '9007199254740992' } })).toBe(failure);
    expect(reason(equals, { value: { kind: 'uint64', value: '9007199254740993' } })).toBe(failure);
    expect(reason(equals, { value: { kind: 'string', value: '9007199254740993' } })).toBe(failure);
    expect(reason(equals, { value: { kind: 'double', value: 9007199254740992 } })).toBe(failure);
    expect(reason({ field: ['value'], op: 'equals', value: { kind: 'double', value: -0 } }, { value: { kind: 'double', value: 0 } })).toBe(failure);
  });

  it('implements null, missing and map-only paths without inherited properties', () => {
    const field = ['state'];
    const nullable = { state: { kind: 'null' } } as const;
    expect(reason({ field, op: 'equals', value: { kind: 'null' } }, nullable)).toBeUndefined();
    expect(reason({ field, op: 'equals', value: { kind: 'null' } })).toBe(failure);
    expect(reason({ field, op: 'notEquals', value: { kind: 'null' } })).toBeUndefined();
    expect(reason({ field, op: 'notEquals', value: { kind: 'null' } }, nullable)).toBe(failure);
    expect(reason({ field, op: 'present' }, nullable)).toBe(failure);
    expect(reason({ field, op: 'present' }, { state: { kind: 'bool', value: false } })).toBeUndefined();
    expect(reason({ field, op: 'absent' }, nullable)).toBeUndefined();
    expect(reason({ field: ['state', '0'], op: 'present' }, { state: { kind: 'list', value: [{ kind: 'null' }] } })).toBe(failure);
    expect(reason({ field: ['constructor'], op: 'absent' })).toBeUndefined();
  });

  it('distinguishes unavailable coverage from known failure using escaped JSON pointer segments', () => {
    const condition: ActionCondition = { field: ['a/b', '~field'], op: 'notEquals', value: { kind: 'null' } };
    expect(reason(condition, {}, { kind: 'unknown', paths: [], reason: 'Unknown.' })).toMatch(/unavailable/i);
    expect(reason(condition, {}, { kind: 'partial', paths: ['/a~1b'], reason: 'Partial.' })).toMatch(/unavailable/i);
    expect(reason(condition, {}, { kind: 'partial', paths: ['/a~1b/~0field'], reason: 'Partial.' })).toMatch(/unavailable/i);
    expect(reason(condition, {}, { kind: 'partial', paths: ['/a~1b/~0field/some-child'], reason: 'Partial.' })).toMatch(/unavailable/i);
    expect(reason(condition, {}, { kind: 'partial', paths: ['/a~1b/~0fields'], reason: 'Partial.' })).toBeUndefined();
    expect(reason(condition, {}, { kind: 'partial', paths: ['/a/b/~0field'], reason: 'Partial.' })).toBeUndefined();
    expect(reason(condition, { 'a/b': { kind: 'map', value: { '~field': { kind: 'null' } } } }, {
      kind: 'partial', paths: ['/other'], reason: 'Partial.',
    })).toBe(failure);
  });

  it('uses delivered projection fields, but never treats a cut field as absent', () => {
    const body = { kind: 'map', value: { status: { kind: 'map', value: {
      phase: { kind: 'string', value: 'Running' }, stopped: { kind: 'null' },
    } } } } as const;
    const projected = { ...target, record: { ...record, body, coverage: { kind: 'partial', paths: [], projectedFrom: 'complete' } } };
    const running: ActionCondition = { field: ['status', 'phase'], op: 'equals', value: { kind: 'string', value: 'Running' } };
    expect(actionDisabledReason(availability(running, { field: ['status', 'stopped'], op: 'absent' }), projected)).toBeUndefined();
    expect(actionDisabledReason(availability({ ...running, op: 'notEquals' }), projected)).toBe(failure);
    expect(actionDisabledReason(availability(running, { field: ['status', 'missing'], op: 'absent' }), projected)).toMatch(/unavailable/i);
  });

  it('does not mistake incomplete acquisition for a reader-only cut, even with the field present', () => {
    const condition: ActionCondition = { field: ['score'], op: 'present' };
    const body = { score: { kind: 'int64', value: '3' } } as const;
    for (const projectedFrom of ['unknown', 'partial']) {
      expect(reason(condition, body, { kind: 'partial', paths: [], projectedFrom })).toMatch(/unavailable/i);
    }

    expect(reason(condition, body, { kind: 'partial', paths: ['/score'], projectedFrom: 'partial' })).toMatch(/unavailable/i);
    expect(reason(condition, body, { kind: 'partial', paths: ['/other'], projectedFrom: 'partial' })).toBeUndefined();
    expect(reason(condition, body, { kind: 'partial', paths: [], reason: 'Reader projection.' })).toMatch(/unavailable/i);
  });

  it('requires every condition, and a known failed condition suffices when another is unavailable', () => {
    const rule = availability({ field: ['unknown'], op: 'absent' }, { field: ['state'], op: 'present' });
    const partial = { kind: 'partial', paths: ['/unknown'], reason: 'Partial.' };
    expect(actionDisabledReason(rule, { ...target, record })).toBe(failure);
    expect(actionDisabledReason(rule, { ...target, record: { ...record, coverage: partial } })).toBe(failure);
    const body = { kind: 'map', value: { state: { kind: 'list', value: [] } } } as const;
    expect(actionDisabledReason(rule, { ...target, record: { ...record, body, coverage: partial } })).toMatch(/unavailable/i);
    expect(actionDisabledReason(rule, { ...target, record: { ...record, body } })).toBeUndefined();
  });

  it('treats a provider-arm-only availability as unavailable evidence, with or without a record', () => {
    // The SDK omits `representation` and `when` on the wire when only `provider` is declared. The host reads no provider arm yet, so the item stays disabled.
    const providerOnly = { reason: failure, provider: { operations: ['widgets:update'] } } as unknown as ActionAvailability;
    expect(actionDisabledReason(providerOnly, target)).toMatch(/unavailable/i);
    expect(actionDisabledReason(providerOnly, { ...target, record })).toMatch(/unavailable/i);
  });
});
